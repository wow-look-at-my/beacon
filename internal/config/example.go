// example.go holds Example.

package config

import _ "embed"

// Example is a commented monitor file that `beacon config example` prints.
//
//go:embed example.xml
var Example []byte
