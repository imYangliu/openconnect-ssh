// Command tunless-icon assembles a macOS icon family from the tray's vector glyph.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"github.com/imyangliu/tunless/internal/desktop"
	"os"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: tunless-icon output.icns")
		os.Exit(2)
	}
	var payload bytes.Buffer
	for _, entry := range []struct {
		tag  string
		size int
	}{{"icp4", 16}, {"icp5", 32}, {"icp6", 64}, {"ic07", 128}, {"ic08", 256}, {"ic09", 512}, {"ic10", 1024}} {
		data := desktop.IconPNG("ready", entry.size)
		payload.WriteString(entry.tag)
		binary.Write(&payload, binary.BigEndian, uint32(len(data)+8))
		payload.Write(data)
	}
	header := binary.BigEndian.AppendUint32([]byte("icns"), uint32(payload.Len()+8))
	if err := os.WriteFile(os.Args[1], append(header, payload.Bytes()...), 0644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
