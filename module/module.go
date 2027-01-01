// Package module is the registry of the optional features compiled into V2bX.
//
// The embedding process owns the upgrade lifecycle. Desuwa advertises
// audit and chain capabilities according to each node's configuration.
package module

import (
	"slices"
	"sync"
)

var (
	mu       sync.RWMutex
	features = map[string]map[string]bool{} // feature -> core types
)

// Register declares which core can run the feature.
func Register(feature string, cores ...string) {
	mu.Lock()
	defer mu.Unlock()
	if features[feature] == nil {
		features[feature] = map[string]bool{}
	}
	for _, c := range cores {
		features[feature][c] = true
	}
}

// For lists, sorted, the features a node served by the given core type has.
func For(core string) []string {
	mu.RLock()
	defer mu.RUnlock()
	var list []string
	for name, cores := range features {
		if cores[core] {
			list = append(list, name)
		}
	}
	slices.Sort(list)
	return list
}

var started []func(error)

// OnStarted runs f once the program has (or hasn't) started its nodes: err is why not.
func OnStarted(f func(err error)) {
	mu.Lock()
	defer mu.Unlock()
	started = append(started, f)
}

// Started tells the features that the program's nodes are up (err nil) or couldn't start; cmd
// calls it once per start.
func Started(err error) {
	mu.RLock()
	hooks := append([]func(error){}, started...)
	mu.RUnlock()
	for _, f := range hooks {
		f(err)
	}
}
