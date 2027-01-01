package panel

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
)

// ProgramVersion is this build's version, named in every request (cmd sets it)
var ProgramVersion = "dev"

// instance names this run of the program in every request: one program serves several nodes,
// and the panel tells which run together by it
var instance = func() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}()

var (
	hooksMu  sync.RWMutex
	headers  []func() map[string]string
	answered []func(nodeID int, header http.Header)
)

// AddHeaders has every request to the panel carry the headers f gives at that moment (module/).
func AddHeaders(f func() map[string]string) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	headers = append(headers, f)
}

// OnAnswer hands f the headers of each answer to a node's config request (module/).
func OnAnswer(f func(nodeID int, header http.Header)) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	answered = append(answered, f)
}

func answer(nodeID int, header http.Header) {
	hooksMu.RLock()
	hooks := append([]func(int, http.Header){}, answered...)
	hooksMu.RUnlock()
	for _, f := range hooks {
		f(nodeID, header)
	}
}
