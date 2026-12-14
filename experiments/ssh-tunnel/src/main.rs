// Fixture-only data path for the local test peer. No real login, routing, TUN,
// persistent credentials, fallback, discovery, recovery or desktop integration.
use rustls::{pki_types::CertificateDer, ClientConfig, ClientConnection, RootCertStore};
use serde_json::Value;
use smoltcp::{
    iface::{Config, Interface, SocketHandle, SocketSet},
    phy::{self, Device, DeviceCapabilities, Medium},
    socket::tcp::{Socket, SocketBuffer, State},
    time::Instant,
    wire::{HardwareAddress, IpAddress, IpCidr},
};
use std::{
    collections::VecDeque,
    env, fs,
    io::{self, BufRead, BufReader, ErrorKind::WouldBlock, Read, Write},
    net::{Shutdown, SocketAddr, TcpStream},
    os::unix::{
        io::AsRawFd,
        net::{UnixListener, UnixStream},
    },
    sync::Arc,
    time::Duration,
};
type Result<T> = std::result::Result<T, Box<dyn std::error::Error>>;
const MTU: usize = 1400;
const MAX_TX: usize = 64;
#[derive(Default)]
struct Wire {
    rx: VecDeque<Vec<u8>>,
    tx: VecDeque<Vec<u8>>,
    pending: Vec<u8>,
}
struct Rx(Vec<u8>);
struct Tx<'a>(&'a mut VecDeque<Vec<u8>>);
impl phy::RxToken for Rx {
    fn consume<R, F: FnOnce(&[u8]) -> R>(self, f: F) -> R {
        f(&self.0)
    }
}
impl phy::TxToken for Tx<'_> {
    fn consume<R, F: FnOnce(&mut [u8]) -> R>(self, n: usize, f: F) -> R {
        let mut b = vec![0; n + 8];
        b[..4].copy_from_slice(b"STF\x01");
        b[4..6].copy_from_slice(&(n as u16).to_be_bytes());
        let value = f(&mut b[8..]);
        self.0.push_back(b);
        value
    }
}
impl Device for Wire {
    type RxToken<'a> = Rx;
    type TxToken<'a> = Tx<'a>;
    fn capabilities(&self) -> DeviceCapabilities {
        let mut c = DeviceCapabilities::default();
        c.medium = Medium::Ip;
        c.max_transmission_unit = MTU;
        c
    }
    fn receive(&mut self, _: Instant) -> Option<(Rx, Tx<'_>)> {
        if self.tx.len() >= MAX_TX {
            return None;
        }
        self.rx.pop_front().map(|b| (Rx(b), Tx(&mut self.tx)))
    }
    fn transmit(&mut self, _: Instant) -> Option<Tx<'_>> {
        if self.tx.len() >= MAX_TX {
            None
        } else {
            Some(Tx(&mut self.tx))
        }
    }
}
impl Wire {
    fn feed(&mut self, tls: &mut ClientConnection) -> Result<()> {
        let mut buf = [0; 32768];
        loop {
            match tls.reader().read(&mut buf) {
                Ok(0) => return Err("TLS ended".into()),
                Ok(n) => self.pending.extend_from_slice(&buf[..n]),
                Err(e) if e.kind() == WouldBlock => break,
                Err(e) => return Err(e.into()),
            }
        }
        let mut p = 0;
        while self.pending.len() - p >= 8 {
            let b = &self.pending[p..];
            let n = u16::from_be_bytes([b[4], b[5]]) as usize;
            if &b[0..4] != b"STF\x01" || b[6] != 0 || b[7] != 0 || n == 0 || n > MTU {
                return Err("unexpected lab record".into());
            }
            if b.len() < n + 8 {
                break;
            }
            self.rx.push_back(b[8..8 + n].to_vec());
            p += n + 8;
        }
        self.pending.drain(..p);
        Ok(())
    }
}
// A fixed TLS fixture, certificate trust is restricted to the test peer.
fn tunnel(addr: SocketAddr, path: &str) -> Result<(TcpStream, ClientConnection)> {
    if !addr.ip().is_loopback() {
        return Err("loopback only".into());
    }
    let mut roots = RootCertStore::empty();
    roots.add(CertificateDer::from(fs::read(path)?))?;
    let cfg = ClientConfig::builder()
        .with_root_certificates(roots)
        .with_no_client_auth();
    let mut tls = ClientConnection::new(Arc::new(cfg), addr.ip().into())?;
    let mut sock = TcpStream::connect(addr)?;
    sock.set_nodelay(true)?;
    sock.set_read_timeout(Some(Duration::from_secs(5)))?;
    sock.set_write_timeout(Some(Duration::from_secs(5)))?;
    let mut s = rustls::Stream::new(&mut tls, &mut sock);
    write!(s,"CONNECT /CSCOSSLC/tunnel HTTP/1.1\r\nHost: {addr}\r\nCookie: webvpn=fixture-only\r\nX-CSTP-Version: 1\r\n\r\n")?;
    s.flush()?;
    let mut header = Vec::new();
    while !header.ends_with(b"\r\n\r\n") {
        if header.len() > 2048 {
            return Err("bad fixture".into());
        }
        let mut c = [0; 1];
        s.read_exact(&mut c)?;
        header.push(c[0]);
    }
    let h = std::str::from_utf8(&header)?;
    if !h.starts_with("HTTP/1.1 200 ")
        || !h.contains("X-CSTP-Address: 10.20.0.2\r\n")
        || !h.contains("X-CSTP-MTU: 1400\r\n")
    {
        return Err("wrong fixture settings".into());
    }
    tls.set_buffer_limit(Some(512 << 10));
    sock.set_nonblocking(true)?;
    Ok((sock, tls))
}
struct Flow {
    pipe: UnixStream,
    h: SocketHandle,
    ready: bool,
    closed: bool,
}
fn accept(
    mut pipe: UnixStream,
    port: u16,
    iface: &mut Interface,
    sockets: &mut SocketSet<'static>,
) -> Result<Flow> {
    pipe.set_nonblocking(false)?;
    pipe.set_read_timeout(Some(Duration::from_secs(3)))?;
    let mut line = String::new();
    BufReader::new((&mut pipe).take(4096)).read_line(&mut line)?;
    let r: Value = serde_json::from_str(&line)?;
    if r["action"] != "connect"
        || r["host"] != "10.20.0.1"
        || r["port"] != "2222"
        || r["via"] != "test"
    {
        return Err("wrong fixture request".into());
    }
    pipe.set_nonblocking(true)?;
    let buf = || SocketBuffer::new(vec![0u8; 1024 << 10]);
    let mut s = Socket::new(buf(), buf());
    s.set_nagle_enabled(false);
    s.set_congestion_control(smoltcp::socket::tcp::CongestionControl::Reno);
    s.set_timeout(Some(smoltcp::time::Duration::from_secs(45)));
    s.connect(iface.context(), (IpAddress::v4(10, 20, 0, 1), 2222), port)
        .map_err(|_| "tcp setup")?;
    Ok(Flow {
        pipe,
        h: sockets.add(s),
        ready: false,
        closed: false,
    })
}
impl Flow {
    fn service(&mut self, s: &mut Socket<'_>) -> Result<i16> {
        if !self.ready && s.state() == State::Established {
            self.pipe.write_all(b"{}\n")?;
            self.ready = true;
        }
        if !self.ready {
            return Ok(0);
        }
        while s.can_send() {
            let count = s
                .send(|p| match self.pipe.read(p) {
                    Ok(n) => (n, Ok(n)),
                    Err(e) if e.kind() == WouldBlock => (0, Ok(usize::MAX)),
                    Err(e) => (0, Err(e)),
                })
                .map_err(|_| "send")??;
            if count == 0 {
                s.close();
                break;
            }
            if count == usize::MAX {
                break;
            }
        }
        while s.can_recv() {
            let n = s
                .recv(|p| match self.pipe.write(p) {
                    Ok(n) => (n, Ok(n)),
                    Err(e) if e.kind() == WouldBlock => (0, Ok(0)),
                    Err(e) => (0, Err(e)),
                })
                .map_err(|_| "recv")??;
            if n == 0 {
                break;
            }
        }
        if !s.may_recv() && !self.closed {
            self.pipe.shutdown(Shutdown::Write)?;
            self.closed = true;
        }
        let mut events = 0;
        if s.can_send() {
            events |= libc::POLLIN
        }
        if s.can_recv() {
            events |= libc::POLLOUT
        }
        Ok(events)
    }
}
fn fd(sock: &impl AsRawFd, events: i16) -> libc::pollfd {
    libc::pollfd {
        fd: sock.as_raw_fd(),
        events,
        revents: 0,
    }
}
fn main() -> Result<()> {
    let a: Vec<_> = env::args().collect();
    if a.len() != 4 {
        return Err("expected socket, fixture address and DER root".into());
    }
    let (mut io, mut tls) = tunnel(a[2].parse()?, &a[3])?;
    let listener = UnixListener::bind(&a[1])?;
    listener.set_nonblocking(true)?;
    let mut wire = Wire::default();
    let mut iface = Interface::new(Config::new(HardwareAddress::Ip), &mut wire, Instant::now());
    iface.update_ip_addrs(|ips| {
        ips.push(IpCidr::new(IpAddress::v4(10, 20, 0, 2), 24))
            .unwrap()
    });
    let mut sockets = SocketSet::new(vec![]);
    let mut flows: Vec<Flow> = vec![];
    let mut port = 32000u16;
    let mut fds = Vec::new();
    loop {
        fds.clear();
        fds.push(fd(&listener, libc::POLLIN));
        fds.push(fd(&io, libc::POLLIN));
        let now = Instant::now();
        iface.poll(now, &mut wire, &mut sockets);
        for flow in &mut flows {
            let s = sockets.get_mut::<Socket>(flow.h);
            let events = flow.service(s)?;
            if events != 0 {
                fds.push(fd(&flow.pipe, events))
            }
        }
        // Let a burst leave as separate TLS records in one poll cycle.
        for _ in 0..MAX_TX {
            let n = wire.tx.len();
            iface.poll_egress(now, &mut wire, &mut sockets);
            if n == wire.tx.len() || wire.tx.len() >= MAX_TX {
                break;
            }
        }
        flows.retain(|flow| {
            if matches!(
                sockets.get::<Socket>(flow.h).state(),
                State::Closed | State::TimeWait
            ) {
                sockets.remove(flow.h);
                false
            } else {
                true
            }
        });
        if !tls.wants_write() {
            while let Some(record) = wire.tx.pop_front() {
                tls.writer().write_all(&record)?;
            }
        }
        while tls.wants_write() {
            match tls.write_tls(&mut io) {
                Ok(0) => return Err("short TLS write".into()),
                Ok(_) => {}
                Err(e) if e.kind() == WouldBlock => {
                    fds[1].events |= libc::POLLOUT;
                    break;
                }
                Err(e) => return Err(e.into()),
            }
        }
        let delay = if wire.rx.is_empty() {
            iface
                .poll_delay(Instant::now(), &sockets)
                .map(|d| d.total_millis().min(1000) as i32)
                .unwrap_or(1000)
        } else {
            0
        };
        // SAFETY: fds has initialized entries, live descriptors and no outstanding borrows.
        if unsafe { libc::poll(fds.as_mut_ptr(), fds.len() as _, delay) } < 0 {
            let e = io::Error::last_os_error();
            if e.kind() == io::ErrorKind::Interrupted {
                continue;
            }
            return Err(e.into());
        }
        if fds[0].revents != 0 {
            let (pipe, _) = listener.accept()?;
            flows.push(accept(pipe, port, &mut iface, &mut sockets)?);
            port = if port == 63000 { 32000 } else { port + 1 };
        }
        if fds[1].revents & libc::POLLIN != 0 {
            while wire.rx.len() < MAX_TX {
                match tls.read_tls(&mut io) {
                    Ok(0) => return Err("TLS closed".into()),
                    Ok(_) => {
                        tls.process_new_packets()?;
                        wire.feed(&mut tls)?;
                    }
                    Err(e) if e.kind() == WouldBlock => break,
                    Err(e) => return Err(e.into()),
                }
            }
        }
    }
}
