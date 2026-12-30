package js

// The AST. The resolver (scope.go) fills in ref and scope fields; the
// compiler (compile.go) turns nodes into closures.

type node interface{ position() int }

type at int

func (p at) position() int { return int(p) }

type (
	expr interface{ node }
	stmt interface{ node }
	// pattern is an assignment target: *ident, *member, *arrayPat,
	// *objectPat or *defaultPat.
	pattern interface{ node }
)

type (
	numLit struct {
		at
		v float64
	}
	strLit struct {
		at
		v string
	}
	constLit struct { // undefined-like constants: null, true, false
		at
		v Value
	}
	regexLit struct {
		at
		src, flags string
	}
	templateLit struct {
		at
		cooked []string
		bad    []bool // cooked value is undefined
		raw    []string
		exprs  []expr
		tag    expr
	}
	ident struct {
		at
		name string
		ref  *ref
	}
	thisExpr struct {
		at
		ref *ref // nil when the frame's own receiver applies
	}
	newTarget struct {
		at
		ref *ref
	}
	arrayLit struct {
		at
		elems []expr // nil for holes, may be *spread
	}
	objectLit struct {
		at
		props []*propDef
	}
	funcExpr struct {
		at
		fn *function
	}
	classExpr struct {
		at
		name     string
		super    expr
		ctor     *function
		members  []*propDef
		scope    *cscope // holds the inner name binding and private names
		ref      *ref    // inner binding of name
		privates map[string]*Symbol
	}
	unary struct {
		at
		op string
		x  expr
	}
	update struct {
		at
		op     string
		prefix bool
		x      expr
	}
	binary struct {
		at
		op   string
		a, b expr
	}
	logical struct {
		at
		op   string
		a, b expr
	}
	assign struct {
		at
		op string // "=", "+=", ...
		to pattern
		v  expr
	}
	cond struct {
		at
		test, a, b expr
	}
	call struct {
		at
		fn       expr
		args     []expr
		optional bool
	}
	newExpr struct {
		at
		fn   expr
		args []expr
	}
	member struct {
		at
		obj      expr
		name     string // when key is nil
		key      expr
		optional bool
		private  bool
	}
	superRef struct { // only as member.obj or call.fn
		at
		home *ref
		this *ref
		fn   *ref
		nt   *ref
	}
	optChain struct { // bounds the short-circuit of an optional chain
		at
		x expr
	}
	seq struct {
		at
		list []expr
	}
	spread struct {
		at
		x expr
	}
	yield struct {
		at
		x        expr
		delegate bool
	}
	await struct {
		at
		x expr
	}
	paren struct { // parenthesised expression, needed to reject (a)=>...
		at
		x     expr
		arrow []expr // as arrow parameters
		rest  pattern
		comma bool // had a trailing comma or was empty: only valid as arrow head
	}
	privateIn struct {
		at
		name string
		x    expr
	}
)

type propDef struct {
	at
	name    string // when key is nil
	key     expr   // computed
	private bool
	static  bool
	kind    propKind
	value   expr      // init value; nil for a field without initialiser
	fn      *function // methods, accessors, field initialisers, static blocks
	cover   expr      // "{a = 1}": default value, valid only as a pattern
	short   bool
}

type propKind uint8

const (
	pInit propKind = iota
	pMethod
	pGet
	pSet
	pSpread
	pField
	pStaticBlock
)

type (
	arrayPat struct {
		at
		elems []pattern // nil for holes
		rest  pattern
	}
	objectPat struct {
		at
		props []patProp
		rest  pattern
	}
	defaultPat struct {
		at
		to  pattern
		def expr
	}
)

type patProp struct {
	name string
	key  expr
	to   pattern
}

type function struct {
	at
	name     string
	params   []pattern
	rest     pattern
	body     []stmt
	expr     expr // concise arrow body
	arrow    bool
	async    bool
	gen      bool
	strict   bool
	method   bool // not a constructor
	class    bool // class constructor
	derived  bool
	selfName bool // named function expression: name is bound inside
	src      string
	nparams  int // .length

	// Filled in by the resolver.
	scope   *cscope
	fs      *funcState
	self    *ref
	hoisted []*funcDecl
	thisRef *ref
	argsRef *ref
	ntRef   *ref
	homeRef *ref
	fnRef   *ref
}

type (
	varDecl struct {
		at
		kind  string // var, let, const
		decls []declarator
	}
	funcDecl struct {
		at
		fn  *function
		ref *ref
		// annexB is the function-level var that a block-level function in
		// sloppy mode also assigns.
		annexB *ref
	}
	classDecl struct {
		at
		cls *classExpr
		ref *ref
	}
	returnStmt struct {
		at
		x expr
	}
	ifStmt struct {
		at
		test expr
		a, b stmt
	}
	forStmt struct {
		at
		init         node // *varDecl, expr or nil
		test, update expr
		body         stmt
		scope        *cscope
	}
	forIn struct {
		at
		decl  *varDecl // or nil
		to    pattern
		x     expr
		body  stmt
		of    bool
		await bool
		scope *cscope
	}
	whileStmt struct {
		at
		test expr
		body stmt
		do   bool
	}
	jumpStmt struct {
		at
		cont  bool
		label string
	}
	throwStmt struct {
		at
		x expr
	}
	tryStmt struct {
		at
		body    *block
		param   pattern
		catch   *block
		finally *block
		scope   *cscope // catch parameter
	}
	switchStmt struct {
		at
		x     expr
		cases []switchCase
		scope *cscope
		funcs []*funcDecl
	}
	block struct {
		at
		list  []stmt
		scope *cscope
		funcs []*funcDecl
	}
	exprStmt struct {
		at
		x expr
	}
	labeled struct {
		at
		labels []string
		body   stmt
	}
	emptyStmt struct{ at }
)

type declarator struct {
	to   pattern
	init expr
}

type switchCase struct {
	test expr // nil for default
	body []stmt
}
