package node

import (
	"sync"

	"github.com/InazumaV/V2bX/api/panel"
)

// What a compiled-in feature (module/) hears from the nodes: each node as it is (re)added under its
// tag, with the panel client that serves it; each traffic report, so a feature reports its own with
// it; and each node going away.
var (
	extMu     sync.RWMutex
	onNode    []func(tag string, api *panel.Client)
	onReport  []func(tag string, api *panel.Client)
	onRemoved []func(tag string)
)

// OnNode runs f whenever a node is added to its core, under the tag it has from then on
func OnNode(f func(tag string, api *panel.Client)) {
	extMu.Lock()
	defer extMu.Unlock()
	onNode = append(onNode, f)
}

// OnReport runs f after each of a node's traffic reports (every push interval)
func OnReport(f func(tag string, api *panel.Client)) {
	extMu.Lock()
	defer extMu.Unlock()
	onReport = append(onReport, f)
}

// OnRemoved runs f when a node is removed for good, or before it is added again under a new tag
func OnRemoved(f func(tag string)) {
	extMu.Lock()
	defer extMu.Unlock()
	onRemoved = append(onRemoved, f)
}

func run[F any](hooks []F, call func(F)) {
	extMu.RLock()
	list := append([]F{}, hooks...)
	extMu.RUnlock()
	for _, f := range list {
		call(f)
	}
}

func (c *Controller) added() {
	run(onNode, func(f func(string, *panel.Client)) { f(c.tag, c.apiClient) })
}

func (c *Controller) reported() {
	run(onReport, func(f func(string, *panel.Client)) { f(c.tag, c.apiClient) })
}

func (c *Controller) removed(tag string) {
	run(onRemoved, func(f func(string)) { f(tag) })
}
