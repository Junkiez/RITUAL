package compiler

import (
	"slices"
	"strings"
)

// Type is spelled as in source: "number", "thuth", "words", "void", the name
// of a glyph or archetype declaration, or an element type followed by "[]".
type Type string

const (
	Number  Type = "number"
	Boolean Type = "thuth"
	String  Type = "words"
	Void    Type = "void"
)

func (t Type) isArray() bool { return strings.HasSuffix(string(t), "[]") }
func (t Type) elem() Type {
	if t == Mat4 {
		return Float
	}
	return t[:max(strings.LastIndexByte(string(t), '['), 0)]
}

// js returns the name of the type for the loader: as in TypeScript, but with
// float, byte and so on, and grids.
func (t Type) js() string {
	switch {
	case t.isMaybe():
		return t.base().js() + "?"
	case t.isArray() || t.isGrid():
		return t.elem().js() + string(t[len(t.elem()):])
	case t == Boolean:
		return "boolean"
	case t == String:
		return "string"
	}
	return string(t)
}

// ts returns the TypeScript name of the type.
func (t Type) ts() string {
	switch {
	case t.isSmall():
		return "number"
	case t == artifact:
		return "File"
	case t == "float[]" || t == "half[]":
		return "Float32Array"
	case t == "byte[]":
		return "Uint8Array"
	case t == "int[]":
		return "Int32Array"
	case t == "tiny[]":
		return "Int8Array"
	case t.isGrid() || t == Mat4:
		return "Grid<" + (t.elem() + "[]").ts() + ">"
	case t.isVec():
		return "[number" + strings.Repeat(", number", t.lanes()-1) + "]"
	case t.isArray():
		return t.elem().ts() + "[]"
	}
	return t.js()
}

// isNamed reports whether t was declared with "glyph" or "archetype".
func (t Type) isNamed() bool {
	return !t.isArray() && !t.isGrid() && !t.isFixed() && t != Number && !t.isSmall() && t != Boolean && t != String && t != Void
}

// Glyph is an enumeration. A value is stored as the index of its name.
type Glyph struct {
	Name  string
	Names []string
	at    []Pos // of the names
}

// Archetype is a structure. A value is a pointer to its fields, 8 bytes each, or 16 for
// a float3 or float4.
type Archetype struct {
	Name   string
	Pos    Pos
	Fields []Param

	charms []charm
	maker  *Func   // what "evoke" calls, if there are enchantments or wards; see charms.go
	wards  []*Func // for changes of its fields
}

// field returns the index of a field, or -1.
func (r *Archetype) field(name string) int {
	return slices.IndexFunc(r.Fields, func(f Param) bool { return f.Name == name })
}

// Var is a resolved variable: a wasm local or global.
type Var struct {
	Name   string
	Type   Type
	Const  bool
	Global bool
	Index  int

	fn       *Func    // that has the variable, unless it is global
	captured bool     // a copy, in an arm of a coven, of a variable around it
	whole    int      // what a top-level immortal always is, if that is a small whole number, or 0; see counters.go
	value    *float64 // of an immortal that only stands for a written number; see whole.go
	start    Expr     // the value of an immortal, for shaders.go

	pos    Pos
	param  bool
	broken bool // its value is a mistake, so nothing is known about it; see study.go
}

type Param struct {
	Name string
	Type Type
	Pos  Pos
}

type Func struct {
	Name     string
	Pos      Pos
	Params   []Param
	Result   Type
	Body     []Stmt
	Exported bool
	Declared bool   // host import
	From     string // JS module that provides a declared function; "" means a global

	Falters Type // what it can falter with, or ""
	Distant bool // declared, and answers later
	waits   bool // may wait, so it is compiled to a frame; see waiting.go

	vars     []*Var    // parameters
	outer    *Func     // for an arm of a coven: the function around it
	captures []capture // variables of outer that the arm uses
	stops    bool      // may run under a deadline, so it has to look at the clock
	recurs   bool      // may call itself, directly or through others
	hint     Type      // what the arm should give, if known
	given    bool      // the arm has a "give", so that Result is known
	never    bool      // the arm never ends normally

	relic    *string // for one that should not be used anymore: what to do instead, or ""
	charms   []charm // decorators, outermost first; gone after weaving
	inner    *Func   // what a wrapper made by weave passes its arguments to
	hidden   bool    // reachable only through its wrapper, not by name
	charmPos *Pos    // of a ready-made enchantment, whose own positions mean nothing
	charm    string  // where a wrapper comes from, for error messages
	op       string  // for a sigil: its operator
	kind     string  // "ward", "curse" or "runes", or "archetype" for one that makes it; otherwise a ritual

	runes, runeLocals string // instructions, see runes.go

	explicitResult bool
	locals         []Type // params first; filled in by the checker and codegen
}

type capture struct{ from, to *Var }

// charm is a use of an enchantment or ward: @name(args)
type charm struct {
	name string
	pos  Pos
	args []Expr
}

// Enchantment is a template: weave parses its body again for every use, so
// that each copy is checked against the ritual it wraps.
type Enchantment struct {
	Name   string
	Params []Param
	toks   []token
	body   int  // index of its first token
	ready  bool // comes with the compiler
}

type Program struct {
	Glyphs       []*Glyph
	Archetypes   []*Archetype
	Spirits      []*Spirit
	Funcs        []*Func
	Curses       []*Curse
	Main         *Func // top-level statements
	Enchantments map[string]*Enchantment
	Wards        map[string]*Func
	warded       bool // whether an archetype has wards

	templates map[string][]*template // rituals for any type; see anytype.go
	ready     int                    // the file with the ready-made ones, or 0 if it was not needed

	kinds      []string     // archetypes that belong to a spirit; see spirits.go
	tags       map[Type]int // their places in kinds, from 1 on
	glyphNames map[Type]bool

	files    []*sourceFile // the main one first; see files.go
	warnings []string
	study    *Study // for an editor, or nil; see study.go
}

// ---- Expressions ----

type Expr interface {
	position() Pos
	typ() Type
	setType(Type)
	as() Type
	setAs(Type)
	from() Type
	swap() *Flow
	isDone() bool
	finish()
}

type exprBase struct {
	Pos Pos
	T   Type // filled in by the checker
	As  Type // Float or Byte if the value is stored as that, so it has to be rounded

	From Type // Float or Byte if the value was read from one, so it needs no rounding

	Swap *Flow // what the checker made of an entry of a tome, instead of the expression
	Done bool  // checked, so that it is not checked again
}

func (e *exprBase) position() Pos  { return e.Pos }
func (e *exprBase) typ() Type      { return e.T }
func (e *exprBase) setType(t Type) { e.T = t }
func (e *exprBase) as() Type       { return e.As }
func (e *exprBase) setAs(t Type)   { e.As = t }
func (e *exprBase) from() Type     { return e.From }
func (e *exprBase) swap() *Flow    { return e.Swap }
func (e *exprBase) isDone() bool   { return e.Done }
func (e *exprBase) finish()        { e.Done = true }

// readFrom notes that the value comes from a place of type t, and returns the
// type to work with.
func (e *exprBase) readFrom(t Type) Type {
	if t != t.num() {
		e.From = t
	}
	return t.num()
}

type (
	NumLit struct {
		exprBase
		Val float64
	}
	StrLit struct {
		exprBase
		Val []uint16
	}
	BoolLit struct {
		exprBase
		Val bool
	}
	TemplateLit struct {
		exprBase
		Parts []Expr
	}
	ArrayLit struct {
		exprBase
		Elems []Expr
		Dims  []int // if this makes a grid; then Elems has all the numbers
	}
	Ident struct {
		exprBase
		Name string
		Var  *Var
	}
	Unary struct {
		exprBase
		Op   string
		X    Expr
		Call *Call // instead, if it is a sigil; see sigils.go
	}
	Binary struct {
		exprBase
		Op   string
		L, R Expr
		Call *Call // instead, if it is a sigil
	}
	Logical struct { // && and ||
		exprBase
		Op   string
		L, R Expr
		Cond bool // used only for its truthiness, so the operand types may differ
	}
	Ternary struct {
		exprBase
		Cond, Then, Else Expr
	}
	Assign struct {
		exprBase
		Op     string // "" for plain =, otherwise the binary operator
		Target Expr   // *Ident, *Index or *Member
		Value  Expr
		Call   *Call // instead of the operator, if that is a sigil; its first argument is Held
	}
	Update struct { // ++ and --
		exprBase
		Op     string // "+" or "-"
		Prefix bool
		Target Expr
	}
	Call struct {
		exprBase
		Callee  Expr
		Args    []Expr
		Fn      *Func  // user or host function
		Flow    *Flow  // instead of all that; see flows.go
		Builtin string // otherwise, e.g. "Math.sqrt", "string.substring"
		Piped   bool   // written as x |> f; see pipes.go
	}
	Member struct {
		exprBase
		X     Expr
		Name  string
		Glyph int   // index of the value, if X names a glyph; otherwise -1
		Field int   // index of the field, if X is an archetype; otherwise -1
		Lanes []int // of a small vector, such as 0 for v.x; see lanes.go
		Flow  *Flow // instead, for the length of a flow
		At    Pos   // of the name; Pos is that of the dot
	}
	// Pass calls Fn with the parameters of the current wrapper, by index.
	// It is what "unleash()" means, and how a ward gets its arguments.
	Pass struct {
		exprBase
		Fn   *Func
		Args []int
		Vars []*Var // filled in by the checker
	}
	// Salvage gives the value of X, or of Else if X falters.
	Salvage struct {
		exprBase
		X, Else Expr
		Body    *Block      // instead of Else
		Why     *Declarator // or nil; the reason, in Body
		Stmt    bool        // the value is not used
	}
	// Coven runs its arms at once. It has several, or one that runs for
	// every element of Over. A clash ends when the first one succeeds.
	Coven struct {
		exprBase
		Clash     bool
		First     bool // a clash that also ends when an arm falters
		Limit     Expr // how many run at once, or nil
		Loop      *Declarator
		LoopConst bool
		Over      Expr
		Arms      []*Arm
		Stmt      bool
		falters   Type
	}
	Arm struct {
		Fn    *Func
		Decl  *Declarator // or nil; gets the result
		Const bool
	}
	// CharmArg is a value given to an enchantment, evaluated in the global scope.
	CharmArg struct {
		exprBase
		X Expr
	}
	ArchetypeLit struct { // evoke Name { field: value }
		exprBase
		Name   string
		At     Pos // of the name
		Fields []*FieldInit
		Bare   bool // inside of the enchantments
	}
	FieldInit struct {
		Name  string
		Pos   Pos
		Value Expr
		Index int // filled in by the checker
	}
	Index struct {
		exprBase
		X, I Expr
		More []Expr // the other indices of a grid
		Make Type   // for float[n] and the like: what it makes
		Flat bool   // in a loop over all floats of a vector or grid; see expand.go
		adds bool   // rounds add to it that also add to others; see gpu.go
	}
)

// ---- Statements ----

type Stmt interface{}

type (
	Declarator struct {
		Name string
		Pos  Pos
		Type Type // annotation, or ""
		Init Expr // or nil
		Var  *Var
	}
	VarDecl struct {
		Const bool
		Decls []*Declarator
	}
	ExprStmt struct{ X Expr }
	Block    struct{ Body []Stmt }
	If       struct {
		Cond       Expr
		Then, Else Stmt // Else may be nil
		Divine     *Divine
	}
	While struct {
		Cond  Expr
		Body  Stmt
		outer int // how many variables are declared before the body; see regions.go
	}
	DoWhile struct {
		Body  Stmt
		Cond  Expr
		outer int
	}
	For struct {
		Init Stmt // or nil
		Cond Expr // or nil
		Post Expr // or nil
		Body Stmt

		outer int
		gpu   *Pos // as in ForOf
		card  *script
		paint *painting
	}
	ForOf struct {
		Index *Declarator // or nil
		Decl  *Declarator
		Cons  bool
		X     Expr
		Body  Stmt
		As    Stmt // what to run instead, if X is a flow; see flows.go

		outer int
		gpu   *Pos      // of "@gpu" in front of it, or nil; see gpu.go
		card  *script   // how the graphics card does it, or nil; see shaders.go
		paint *painting // for shapes in order, or nil; see shapes.go
	}
	Return struct {
		Pos Pos
		X   Expr // or nil
	}
	Doom   struct{ X Expr }
	Falter struct {
		Pos Pos
		X   Expr
	}
	Bury struct { // runs Body when its block ends, however it ends
		Pos  Pos
		Body Stmt
	}
	// Curse runs Fn whenever Cond turns from no to yes.
	Curse struct {
		Cond    Expr
		Fn      *Func
		sources map[source]bool
		locals  []Type // for the condition, which runs in a function of its own
		check   *Func  // generated; see curseCheck
		state   int    // index of the wasm global
	}
	Branch struct { // break or continue
		Lift     bool // "banish" outside of a loop in a curse: ends the curse
		Pos      Pos
		Continue bool
	}
)
