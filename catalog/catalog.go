// Package catalog holds the component catalog generated from the Alloy
// registry (see docs/spikes.md, S4) and helpers to query it.
package catalog

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
)

// AlloyVersion is the Alloy release the catalog was generated from.
const AlloyVersion = "v1.22.1"

//go:embed alloy-v1.22.1.json
var raw []byte

// Field is an argument, export or block field of a component.
type Field struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"` // attr | block | enum | label
	Type     string  `json:"type"`
	Optional bool    `json:"optional,omitempty"`
	Default  string  `json:"default,omitempty"`
	Repeated bool    `json:"repeated,omitempty"`
	Fields   []Field `json:"fields,omitempty"`
}

// Component describes one registered component.
type Component struct {
	Name      string  `json:"name"`
	Stability string  `json:"stability"`
	Community bool    `json:"community,omitempty"`
	Args      []Field `json:"args"`
	Exports   []Field `json:"exports"`
}

var (
	once   sync.Once
	byName map[string]*Component
	list   []Component
)

func load() {
	once.Do(func() {
		if err := json.Unmarshal(raw, &list); err != nil {
			panic("catalog: " + err.Error())
		}
		byName = make(map[string]*Component, len(list))
		for i := range list {
			byName[list[i].Name] = &list[i]
		}
	})
}

// Raw returns the catalog JSON as embedded.
func Raw() []byte { return raw }

// Get returns the component with the given name, or nil.
func Get(name string) *Component {
	load()
	return byName[name]
}

// Names returns every component name.
func Names() []string {
	load()
	out := make([]string, len(list))
	for i, c := range list {
		out[i] = c.Name
	}
	return out
}

// Arg returns the top-level argument with the given name, or nil.
func (c *Component) Arg(name string) *Field {
	for i := range c.Args {
		if c.Args[i].Name == name {
			return &c.Args[i]
		}
	}
	return nil
}

// Export returns the export with the given name, or nil.
func (c *Component) Export(name string) *Field {
	for i := range c.Exports {
		if c.Exports[i].Name == name {
			return &c.Exports[i]
		}
	}
	return nil
}

var receiverType = regexp.MustCompile(`LogsReceiver|otelcol\.Consumer|Appendable`)

// IsReceiverType reports whether values of this Go type receive data that is
// pushed to them (loki.LogsReceiver, otelcol.Consumer, storage.Appendable...).
// A reference to such a value means data flows from the component holding
// the reference to the component exporting it.
func IsReceiverType(goType string) bool {
	return receiverType.MatchString(goType)
}

// IsReceiverName is the fallback when no type is known: by Alloy convention
// receivers are exported as "receiver"/"input" and consumed by "forward_to".
func IsReceiverName(name string) bool {
	switch strings.ToLower(name) {
	case "receiver", "receivers", "input", "forward_to":
		return true
	}
	return false
}
