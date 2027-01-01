package panel

import (
	"net/http"
	"strings"
)

// Notifications connects V2bX identity and upgrade notifications to the
// embedded service. No second controller polls the same node.
type Notifications struct{ Upgrade bool }

func (n Notifications) Headers(_ int) map[string]string {
	out := map[string]string{"X-V2bX-Version": ProgramVersion, "X-V2bX-Instance": instance}
	if machine != "" {
		out["X-V2bX-Machine"] = machine
	}
	if n.Upgrade {
		hooksMu.RLock()
		sources := append([]func() map[string]string{}, headers...)
		hooksMu.RUnlock()
		for _, f := range sources {
			for k, v := range f() {
				if strings.HasPrefix(k, "X-V2bX-Upgrade-") {
					out[k] = v
				}
			}
		}
	}
	return out
}
func (n Notifications) Answer(id int, h map[string][]string) {
	if n.Upgrade {
		answer(id, http.Header(h))
	}
}
