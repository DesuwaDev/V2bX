package counter

import (
	"io"
	"net"
	"testing"
)

// Every byte read or written through Read / Write counts, however many calls it takes (they used
// to store the last call's size instead of adding it, so a period's total shrank to one read).
func TestConnCounterReadWriteAddUp(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	s := &TrafficStorage{}
	conn := NewConnCounter(server, s)

	go func() {
		for _, n := range []int{100, 200, 300} {
			_, _ = client.Write(make([]byte, n))
		}
	}()
	buf := make([]byte, 1024)
	read := 0
	for read < 600 {
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		read += n
	}
	if got := s.UpCounter.Load(); got != 600 {
		t.Fatalf("up = %d, want 600", got)
	}

	go func() { _, _ = io.Copy(io.Discard, client) }()
	for _, n := range []int{10, 20, 30} {
		if _, err := conn.Write(make([]byte, n)); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.DownCounter.Load(); got != 60 {
		t.Fatalf("down = %d, want 60", got)
	}
}
