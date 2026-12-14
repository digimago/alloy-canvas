//go:build ignore

// Spike S4: generate a component catalog from Alloy's registry.
//
// This file is not built in this repo. Copy it to cmd/catalog-gen/main.go in
// a checkout of grafana/alloy (it imports internal/ packages, which only
// works from inside that module) and run:
//
//	go run ./cmd/catalog-gen > catalog.json
package main

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/grafana/alloy/internal/component"
	_ "github.com/grafana/alloy/internal/component/all"
	"github.com/grafana/alloy/syntax"
)

type Field struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"` // attr | block | enum | label | squash
	Type     string  `json:"type"` // Go type, e.g. []loki.LogsReceiver
	Optional bool    `json:"optional,omitempty"`
	Default  string  `json:"default,omitempty"` // Alloy syntax
	Repeated bool    `json:"repeated,omitempty"`
	Fields   []Field `json:"fields,omitempty"` // for blocks
}

type Component struct {
	Name      string  `json:"name"`
	Stability string  `json:"stability"`
	Community bool    `json:"community,omitempty"`
	Args      []Field `json:"args"`
	Exports   []Field `json:"exports"`
}

func main() {
	var out []Component
	for _, name := range component.AllNames() {
		r, _ := component.Get(name)
		c := Component{Name: name, Stability: strings.Trim(r.Stability.String(), `"`), Community: r.Community}
		if r.Community {
			c.Stability = "community"
		}
		if r.Args != nil {
			args := r.CloneArguments()
			if d, ok := args.(syntax.Defaulter); ok {
				d.SetToDefault()
			}
			c.Args = fields(reflect.ValueOf(args), 0)
		}
		if r.Exports != nil {
			c.Exports = fields(reflect.ValueOf(r.Exports), 0)
		}
		out = append(out, c)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
}

var durationType = reflect.TypeOf(time.Duration(0))

func fields(v reflect.Value, depth int) []Field {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			if v.Kind() == reflect.Interface {
				return nil
			}
			// Nil block pointer (e.g. one stage.* choice): describe a defaulted value.
			nv := reflect.New(v.Type().Elem())
			if d, ok := nv.Interface().(syntax.Defaulter); ok {
				d.SetToDefault()
			}
			v = nv
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct || depth > 6 {
		return nil
	}
	t := v.Type()
	var res []Field
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		tag, ok := sf.Tag.Lookup("alloy")
		if !ok || !sf.IsExported() {
			continue
		}
		parts := strings.Split(tag, ",")
		f := Field{Name: parts[0], Type: sf.Type.String()}
		if len(parts) > 1 {
			f.Kind = parts[1]
		}
		for _, p := range parts[2:] {
			if p == "optional" {
				f.Optional = true
			}
		}
		fv := v.Field(i)
		switch f.Kind {
		case "squash":
			res = append(res, fields(fv, depth+1)...)
			continue
		case "block", "enum":
			et := sf.Type
			if et.Kind() == reflect.Slice || et.Kind() == reflect.Array {
				f.Repeated = true
				elem := reflect.New(et.Elem())
				if d, ok := elem.Interface().(syntax.Defaulter); ok {
					d.SetToDefault()
				}
				f.Fields = fields(elem.Elem(), depth+1)
			} else {
				f.Fields = fields(fv, depth+1)
			}
		case "attr":
			if !fv.IsZero() {
				if b, err := syntax.MarshalValue(fv.Interface()); err == nil {
					f.Default = string(b)
				}
			}
		}
		res = append(res, f)
	}
	return res
}
