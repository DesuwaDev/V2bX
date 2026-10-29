//go:build audit

package audit

import (
	"net/http"
	"testing"

	"github.com/InazumaV/V2bX/common/audit"
)

func TestFold(t *testing.T) {
	cases := []struct{ host, protocol, want string }{
		{"rr3---sn-a5mekn6r.googlevideo.com", "tls", "googlevideo.com"},
		{"WWW.Example.CO.UK.", "", "example.co.uk"},
		{"1.2.3.4", "", "1.2.3.4"},
		{"[2001:db8::1]", "", "2001:db8::1"},
		{"localhost", "", "localhost"},
		{"router.bittorrent.com", "bittorrent", ""},
	}
	for _, c := range cases {
		if got, _ := fold(c.host, c.protocol); got != c.want {
			t.Errorf("fold(%q) = %q, want %q", c.host, got, c.want)
		}
	}
}

// a recorder with one node "n" (panel id 7) recording the top 2 sites per user, and user u1 = id 11
func setup(t *testing.T) (*recorder, *nodeState) {
	t.Helper()
	r := newRecorder()
	s := &nodeState{id: 7}
	r.nodes.Store("n", s)
	h := http.Header{}
	h.Set("X-V2bX-Audit", "2")
	r.answer(7, h)
	r.uids.Store("u1", 11)
	return r, s
}

func conn(host string, port uint16) *audit.Conn {
	return &audit.Conn{Tag: "n", User: "u1", Source: "9.9.9.9", Host: host, Port: port, Network: "tcp", Protocol: "tls"}
}

func TestCollect(t *testing.T) {
	r, s := setup(t)
	if !r.On("n") || r.On("other") {
		t.Fatal("On")
	}
	a := r.Open(conn("a.youtube.com", 443))
	b := r.Open(conn("b.youtube.com", 443)) // same site as a
	c := r.Open(conn("x.example.org", 443))
	d := r.Open(conn("1.1.1.1", 853))
	a.Up(100)
	b.Down(900)
	c.Down(500)
	d.Up(1)
	for _, f := range []audit.Flow{a, b, c} {
		f.Close()
	}
	r.Refused(conn("blocked.example.net", 443), audit.RefusedDomain)
	r.Refused(conn("blocked.example.net", 443), audit.RefusedDomain)

	rep, commit := r.collect(s)
	// youtube.com (1000 bytes) and example.org (500) are the top 2; 1.1.1.1 goes into "other"
	want := map[string][]int64{"youtube.com": {2, 100, 900}, "example.org": {1, 0, 500}, "": {1, 1, 0}}
	if len(rep.Flows) != 3 {
		t.Fatalf("flows %v", rep.Flows)
	}
	for _, f := range rep.Flows {
		w, ok := want[f[2].(string)]
		if !ok || f[0] != 11 || f[1] != "9.9.9.9" || f[6] != w[0] || f[7] != w[1] || f[8] != w[2] {
			t.Errorf("flow %v", f)
		}
	}
	if len(rep.Refused) != 1 || rep.Refused[0][2] != "example.net" || rep.Refused[0][3] != "domain" || rep.Refused[0][4] != int64(2) {
		t.Errorf("refused %v", rep.Refused)
	}
	if rep.Peaks[11] != 4 {
		t.Errorf("peak %v", rep.Peaks)
	}
	commit()

	// nothing new: no flows; the closed sites are let go, the open one (1.1.1.1) stays
	rep, commit = r.collect(s)
	commit()
	if len(rep.Flows) != 0 || len(rep.Refused) != 0 {
		t.Errorf("second report %v", rep)
	}
	if rep.Peaks[11] != 1 {
		t.Errorf("peak after %v", rep.Peaks)
	}
	if r.size.Load() != 1 {
		t.Errorf("kept %d sites, want 1", r.size.Load())
	}
	d.Up(5)
	d.Close()
	rep, commit = r.collect(s)
	commit()
	if len(rep.Flows) != 1 || rep.Flows[0][7] != int64(5) {
		t.Errorf("third report %v", rep.Flows)
	}
}

// a report the panel didn't take goes again with the next one
func TestUncommittedGoesAgain(t *testing.T) {
	r, s := setup(t)
	f := r.Open(conn("a.example.com", 443))
	f.Up(10)
	f.Close()
	r.collect(s) // not committed
	rep, _ := r.collect(s)
	if len(rep.Flows) != 1 || rep.Flows[0][7] != int64(10) {
		t.Errorf("flows %v", rep.Flows)
	}
}

func TestOff(t *testing.T) {
	r, s := setup(t)
	f := r.Open(conn("a.example.com", 443))
	f.Up(10)
	r.answer(7, http.Header{})
	if r.On("n") || r.size.Load() != 0 {
		t.Fatalf("still on: %v, %d kept", r.On("n"), r.size.Load())
	}
	f.Close()
	if rep, _ := r.collect(s); len(rep.Flows) != 0 {
		t.Errorf("flows %v", rep.Flows)
	}
}

func BenchmarkOpenClose(b *testing.B) {
	r := newRecorder()
	s := &nodeState{id: 1}
	r.nodes.Store("n", s)
	s.top.Store(100)
	c := conn("rr1.googlevideo.com", 443)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			f := r.Open(c)
			f.Up(1500)
			f.Down(1500)
			f.Close()
		}
	})
}

func BenchmarkOff(b *testing.B) {
	r := newRecorder()
	r.nodes.Store("n", &nodeState{id: 1})
	audit.Set(r)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if audit.On("n") {
			b.Fatal("on")
		}
	}
}
