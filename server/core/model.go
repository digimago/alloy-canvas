// Package core turns Alloy files into the graph model the editor shows.
//
// The text is the source of truth: the model is a projection of
// it and is never written back. Edits are done by splicing the original text
// (docs/spikes.md, S2) in a later phase.
package core

// Model is what the browser gets for an opened file or directory.
type Model struct {
	Path     string    `json:"path"`  // opened path, relative to the project root
	Alloy    string    `json:"alloy"` // Alloy version of the catalog and parser
	Files    []File    `json:"files"`
	Scopes   []Scope   `json:"scopes"`
	Nodes    []Node    `json:"nodes"`
	Edges    []Edge    `json:"edges"`
	Problems []Problem `json:"problems"`
	// Declares are the custom components available in the shown files'
	// directories, for the palette.
	Declares []Declare `json:"declares"`
	// Imports are the import blocks in the shown files and what they load.
	Imports []Import `json:"imports"`
	// Layouts holds saved node positions per file, from <file>.canvas.json.
	Layouts map[string]Layout `json:"layouts"`
	// ReadOnly is true when the project cannot be written.
	ReadOnly bool `json:"readOnly"`
}

// Declare is a custom component defined in a module directory.
type Declare struct {
	Name      string   `json:"name"`
	Namespace string   `json:"namespace"` // directory
	File      string   `json:"file"`
	Arguments []string `json:"arguments"`
	Exports   []string `json:"exports"`
}

// Layout is the content of a <file>.canvas.json sidecar.
type Layout struct {
	Version int            `json:"version"`
	Nodes   map[string]Pos `json:"nodes"` // node ID -> position relative to its parent
}

// Pos is a node position on the canvas.
type Pos struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// File is one .alloy file and its text as read from disk.
type File struct {
	Path string `json:"path"`
	Text string `json:"text"`
	Hash string `json:"hash"` // of Text; sent back as the base of an edit
	// Broken is true when the file does not parse; it then has no nodes.
	Broken bool `json:"broken,omitempty"`
}

// Scope is a body that components live in: a file's top level or a declare.
// Component labels are unique per scope, and references resolve per scope.
type Scope struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // file | declare
	Name   string `json:"name"` // file path, or declare label
	File   string `json:"file"`
	Parent string `json:"parent,omitempty"` // enclosing scope
	Node   string `json:"node,omitempty"`   // the declare node, for kind declare
}

// Node kinds.
const (
	KindComponent = "component"
	KindDeclare   = "declare"
	KindArgument  = "argument"
	KindExport    = "export"
	KindImport    = "import"
	KindConfig    = "config" // logging, tracing, http, remotecfg, livedebugging, foreach
)

// configBlocks are Alloy's top-level configuration blocks and language
// constructs that are not components.
var configBlocks = map[string]bool{
	"logging": true, "tracing": true, "http": true, "remotecfg": true,
	"livedebugging": true, "foreach": true,
}

// Origins of a component node.
const (
	OriginBuiltin  = "builtin"  // in the catalog
	OriginCustom   = "custom"   // a declare in the same module directory
	OriginImported = "imported" // <import label>.<declare>; arguments and exports known when the import resolves
	OriginUnknown  = "unknown"
)

// Node is a top-level block of a scope: a component, a declare container, or
// an argument/export/import block.
type Node struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Component string   `json:"component"` // block name, e.g. loki.process, declare, argument
	Label     string   `json:"label"`
	Ref       string   `json:"ref,omitempty"` // how other blocks refer to it: loki.process.default
	Origin    string   `json:"origin,omitempty"`
	Scope     string   `json:"scope"`
	Parent    string   `json:"parent,omitempty"` // declare node this node lives in
	File      string   `json:"file"`
	Range     Range    `json:"range"`
	Comment   string   `json:"comment,omitempty"` // leading comment, as written
	Attrs     []Attr   `json:"attrs"`
	Blocks    []Block  `json:"blocks"`
	Exports   []string `json:"exports"`
	Arguments []string `json:"arguments,omitempty"` // for custom components: the declare's arguments
	Defined   string   `json:"defined,omitempty"`   // custom and imported components: file of the declare
	Target    string   `json:"target,omitempty"`    // import blocks: the project file or folder loaded
	Note      string   `json:"note,omitempty"`      // import blocks: how the target was (not) found
}

// Attribute value kinds.
const (
	AttrRefs  = "refs"  // a reference or a list of references: drawn as edges
	AttrValue = "value" // literals only (strings, numbers, lists/maps of them)
	AttrExpr  = "expr"  // anything else, kept verbatim
)

// Attr is an attribute as written in the file.
type Attr struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind"`
	Text  string   `json:"text"`           // the value expression, verbatim
	Refs  []string `json:"refs,omitempty"` // refs: the references; expr: resolved references inside it
	Range Range    `json:"range"`
	// Shape is "map" or "list" when the value is a plain object or array
	// literal without comments; Entries then holds its items in order (none
	// for {} or []), so the inspector can edit them as rows.
	Shape   string  `json:"shape,omitempty"`
	Entries []Entry `json:"entries,omitempty"`
}

// Entry is one item of a map or list value: Key is the map key (unquoted),
// Text the value expression, verbatim.
type Entry struct {
	Key  string `json:"key,omitempty"`
	Text string `json:"text"`
}

// Block is a nested block (stage.regex, endpoint, rule...), in file order.
type Block struct {
	Name    string  `json:"name"`
	Label   string  `json:"label,omitempty"`
	Index   int     `json:"index"` // among siblings with the same name
	Range   Range   `json:"range"`
	Comment string  `json:"comment,omitempty"`
	Attrs   []Attr  `json:"attrs"`
	Blocks  []Block `json:"blocks"`
}

// Edge is one reference from an attribute to an export of another node.
//
// Exporter/Export is what is referenced, Holder/Attr is where the reference
// is written. Source/Target is the direction data flows: for receivers
// (forward_to = [loki.write.x.receiver]) data goes from the holder to the
// exporter (Push); for everything else (targets = discovery.x.targets) from
// the exporter to the holder.
type Edge struct {
	ID           string `json:"id"`
	Source       string `json:"source"`
	SourceHandle string `json:"sourceHandle"`
	Target       string `json:"target"`
	TargetHandle string `json:"targetHandle"`
	Holder       string `json:"holder"`
	Attr         string `json:"attr"`  // attribute path, e.g. forward_to or endpoint[0].url
	Index        int    `json:"index"` // position in a list of references
	Exporter     string `json:"exporter"`
	Export       string `json:"export"`
	Push         bool   `json:"push"`
	Expr         bool   `json:"expr,omitempty"` // reference inside a larger expression
}

// Problem is an error or warning tied to a place in a file.
type Problem struct {
	Severity string `json:"severity"` // error | warning
	Message  string `json:"message"`
	File     string `json:"file"`
	Range    Range  `json:"range"`
	Node     string `json:"node,omitempty"`
	// Code names a kind of problem the app can help with; Fix is that help.
	Code string `json:"code,omitempty"`
	Fix  *Fix   `json:"fix,omitempty"`
}

// Fix is an automatic repair: either a deprecated function name and its new
// name (Old, New), or a new value for one attribute (Label, Path, Name,
// Value), applied with setAttr.
type Fix struct {
	Old   string     `json:"old,omitempty"`
	New   string     `json:"new,omitempty"`
	Label string     `json:"label,omitempty"`
	Path  []BlockRef `json:"path,omitempty"`
	Name  string     `json:"name,omitempty"`
	Value string     `json:"value,omitempty"`
	// Edit is the same repair as a text change in the file, for the code panel.
	Edit *TextEdit `json:"edit,omitempty"`
}

// TextEdit replaces From..To (UTF-16 offsets, as Range) with Text.
type TextEdit struct {
	From int    `json:"from"`
	To   int    `json:"to"`
	Text string `json:"text"`
}

// Range is a span of a file's text in UTF-16 code units (what JavaScript
// strings and CodeMirror use), with the 1-based line it starts on.
type Range struct {
	From int `json:"from"`
	To   int `json:"to"`
	Line int `json:"line"`
}
