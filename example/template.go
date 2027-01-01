// Package example identifies only an untouched copy of the packaged sample.
package example

import (
	"bytes"
	_ "embed"
)

//go:embed config.json
var sample []byte

func Pristine(b []byte) bool { return bytes.Equal(b, sample) }
