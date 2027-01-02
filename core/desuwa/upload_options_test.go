package desuwa

import "testing"

func TestUploadOptionsPreserveAdmission(t *testing.T) {
	plan, err := Load(fixture(t, t.TempDir(), "nodes", `{
	  "max_total_streams":4096,
	  "Cores":[{"Type":"desuwa","DesuwaOptions":{"max_sessions":256,"max_streams":512}}],
	  "Nodes":[
	    {"NodeID":1,"NodeType":"vless","ApiKey":"local","DesuwaOptions":{"grpc_streams_per_connection":16}},
	    {"NodeID":2,"NodeType":"ss","ApiKey":"local","DesuwaOptions":{"ss_upload_read_buffer":65536}},
	    {"NodeID":3,"NodeType":"vless","ApiKey":"local"},
	    {"NodeID":4,"NodeType":"ss","ApiKey":"local","DesuwaOptions":{"ss_upload_read_buffer":32768}},
	    {"NodeID":5,"NodeType":"vless","ApiKey":"local","DesuwaOptions":{"grpc_streams_per_connection":8}}
	  ]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	f := plan.File
	if len(f.Nodes) != 5 || f.MaxTotalStreams != 4096 {
		t.Fatal("unexpected node count or stream budget")
	}
	for i, n := range f.Nodes {
		if n.MaxSessions != 256 || n.MaxStreams != 512 {
			t.Fatalf("node %d lost its admission limits", i)
		}
		if n.GRPCStreamsPerConn != [5]int{16, 0, 0, 0, 8}[i] || n.SSUploadReadBuffer != [5]int{0, 65536, 0, 32768, 0}[i] {
			t.Fatalf("node %d has incorrect transport options", i)
		}
	}
}
