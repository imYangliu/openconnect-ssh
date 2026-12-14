package daemon

import (
	"fmt"
	"os"

	"github.com/imyangliu/tunless/internal/journal"
	"github.com/imyangliu/tunless/internal/vpn"
)

func observeEvents(socket string, m *vpn.Manager) func() {
	log, err := journal.New(socket)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Tunless event log unavailable; check private runtime directory permissions")
		return func() {}
	}
	events := make(chan vpn.Event, 128)
	done := make(chan struct{})
	m.Observe(events)
	go func() {
		defer close(done)
		warned := false
		for event := range events {
			if err := log.Record(event.Name, event.State, event.Reason); err != nil && !warned {
				fmt.Fprintln(os.Stderr, "Tunless event log write failed")
				warned = true
			}
		}
		_ = log.Record("", "stopped", "")
	}()
	return func() {
		m.Observe(nil)
		close(events)
		<-done
	}
}
