// example.go holds Example.

package config

import _ "embed"

//go:embed example.xml
var Example []byte
