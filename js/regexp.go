package js

import (
	"strings"
	"sync"
	"unicode"
)

// A backtracking regular expression engine for the ECMAScript dialect. The
// pattern is compiled to matcher closures in continuation-passing style and
// runs over UTF-16 code units (or code points with the u flag).

type regex struct {
	groups  int // including group 0
	names   []string
	nameIdx map[string]int
	m       matcher
	icase   bool
	multi   bool
	dotAll  bool
	unicode bool
	prefix  int // code unit every match starts with, or -1
}

type rstate struct {
	in    []uint16
	caps  []int
	steps int
}

type cont func(s *rstate, i int) bool
type matcher func(s *rstate, i int, k cont) bool

type rparser struct {
	src  []rune
	i    int
	re   *regex
	back bool // compiling inside a lookbehind
	refs []string
	all  []string // group names found by a pre-scan
}

type regexError string

func (e regexError) Error() string { return string(e) }

type regexKey struct{ src, flags string }

var (
	regexMu    sync.Mutex
	regexCache = map[regexKey]*regex{}
)

func compileRegexp(src, flags string) (re *regex, err error) {
	key := regexKey{src, flags}
	regexMu.Lock()
	re = regexCache[key]
	regexMu.Unlock()
	if re != nil {
		return re, nil
	}
	re = &regex{groups: 1, names: []string{""}, nameIdx: map[string]int{}, prefix: -1}
	for i, f := range flags {
		if strings.ContainsRune(flags[:i], f) {
			return nil, regexError("Invalid flags supplied to RegExp constructor '" + flags + "'")
		}
		switch f {
		case 'g', 'y', 'd':
		case 'i':
			re.icase = true
		case 'm':
			re.multi = true
		case 's':
			re.dotAll = true
		case 'u', 'v':
			re.unicode = true
		default:
			return nil, regexError("Invalid flags supplied to RegExp constructor '" + flags + "'")
		}
	}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(regexError)
			if !ok {
				panic(r)
			}
			re, err = nil, e
		}
	}()
	p := &rparser{re: re}
	for i := 0; i < len(src); {
		r, n := decodeRune(src[i:])
		p.src = append(p.src, r)
		i += n
	}
	for i := 0; i+3 < len(p.src); i++ {
		if p.src[i] == '\\' {
			i++
		} else if p.src[i] == '(' && p.src[i+1] == '?' && p.src[i+2] == '<' && p.src[i+3] != '=' && p.src[i+3] != '!' {
			p.all = append(p.all, "")
		}
	}
	re.m = p.alt()
	if p.i < len(p.src) {
		panic(regexError("Unmatched ')'"))
	}
	for _, n := range p.refs {
		if _, ok := re.nameIdx[n]; !ok {
			panic(regexError("Invalid named reference"))
		}
	}
	if len(p.src) > 0 && !re.icase && p.src[0] < 0xd800 && !strings.ContainsRune(`\^$.*+?()[]{}|`, p.src[0]) &&
		!strings.ContainsRune(src, '|') && (len(p.src) == 1 || !strings.ContainsRune("*?{", p.src[1])) {
		re.prefix = int(p.src[0])
	}
	regexMu.Lock()
	if len(regexCache) > 500 {
		clear(regexCache)
	}
	regexCache[key] = re
	regexMu.Unlock()
	return re, nil
}

// match attempts a match at exactly position i.
func (re *regex) match(in []uint16, i int) []int {
	s := &rstate{in: in, caps: make([]int, 2*re.groups)}
	return re.matchWith(s, i)
}

func (re *regex) matchWith(s *rstate, i int) []int {
	for k := range s.caps {
		s.caps[k] = -1
	}
	end := -1
	if !re.m(s, i, func(_ *rstate, e int) bool { end = e; return true }) {
		return nil
	}
	s.caps[0], s.caps[1] = i, end
	return s.caps
}

// search finds the first match at or after i.
func (re *regex) search(in []uint16, i int) []int {
	s := &rstate{in: in, caps: make([]int, 2*re.groups)}
	for ; i <= len(in); i++ {
		if re.prefix >= 0 {
			for i < len(in) && int(in[i]) != re.prefix {
				i++
			}
			if i == len(in) {
				return nil
			}
		}
		if c := re.matchWith(s, i); c != nil {
			return c
		}
		if re.unicode && i+1 < len(in) && in[i]&0xfc00 == 0xd800 && in[i+1]&0xfc00 == 0xdc00 {
			i++
		}
	}
	return nil
}

func (p *rparser) more() bool { return p.i < len(p.src) }
func (p *rparser) peek() rune {
	if p.i < len(p.src) {
		return p.src[p.i]
	}
	return -1
}
func (p *rparser) eat(s string) bool {
	r := []rune(s)
	if p.i+len(r) > len(p.src) {
		return false
	}
	for k, c := range r {
		if p.src[p.i+k] != c {
			return false
		}
	}
	p.i += len(r)
	return true
}

func (p *rparser) alt() matcher {
	m := p.seq()
	for p.eat("|") {
		a, b := m, p.seq()
		m = func(s *rstate, i int, k cont) bool { return a(s, i, k) || b(s, i, k) }
	}
	return m
}

func emptyMatch(s *rstate, i int, k cont) bool { return k(s, i) }

func (p *rparser) seq() matcher {
	var list []matcher
	for p.more() && p.peek() != '|' && p.peek() != ')' {
		list = append(list, p.term())
	}
	if p.back { // lookbehind matches right to left
		for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
			list[i], list[j] = list[j], list[i]
		}
	}
	if len(list) == 0 {
		return emptyMatch
	}
	m := list[len(list)-1]
	for i := len(list) - 2; i >= 0; i-- {
		a, b := list[i], m
		m = func(s *rstate, i int, k cont) bool {
			return a(s, i, func(s *rstate, i int) bool { return b(s, i, k) })
		}
	}
	return m
}

func (p *rparser) term() matcher {
	firstGroup := p.re.groups
	var m matcher
	var set charSet // non-nil for single-character atoms
	quantifiable := true
	c := p.src[p.i]
	switch c {
	case '^':
		p.i++
		multi := p.re.multi
		return func(s *rstate, i int, k cont) bool {
			return (i == 0 || multi && isLineEnd(rune(s.in[i-1]))) && k(s, i)
		}
	case '$':
		p.i++
		multi := p.re.multi
		return func(s *rstate, i int, k cont) bool {
			return (i == len(s.in) || multi && isLineEnd(rune(s.in[i]))) && k(s, i)
		}
	case '(':
		p.i++
		m, quantifiable = p.group()
	case '.':
		p.i++
		all := p.re.dotAll
		set = func(r rune) bool { return all || !isLineEnd(r) }
	case '[':
		p.i++
		set = p.class()
	case '\\':
		p.i++
		m, set = p.escape()
	case '*', '+', '?':
		panic(regexError("Nothing to repeat"))
	case '{':
		if p.re.unicode || p.isQuantifier() {
			panic(regexError("Nothing to repeat"))
		}
		p.i++
		set = p.literal(c)
	default:
		if (c == ']' || c == '}') && p.re.unicode {
			panic(regexError("Lone quantifier brackets"))
		}
		p.i++
		set = p.literal(c)
	}
	if set != nil {
		m = p.char(set)
	}
	if m == nil {
		return emptyMatch
	}
	lo, hi, greedy, ok := p.quantifier()
	if !ok {
		return m
	}
	if !quantifiable {
		panic(regexError("Invalid quantifier"))
	}
	if set != nil && !p.back && !p.re.unicode {
		return repeatSet(p.fold(set), lo, hi, greedy)
	}
	return repeat(m, lo, hi, greedy, firstGroup, p.re.groups)
}

func (p *rparser) isQuantifier() bool {
	save := p.i
	_, _, _, ok := p.quantifier()
	p.i = save
	return ok
}

func (p *rparser) quantifier() (lo, hi int, greedy, ok bool) {
	const inf = 1 << 30
	switch {
	case p.eat("*"):
		lo, hi = 0, inf
	case p.eat("+"):
		lo, hi = 1, inf
	case p.eat("?"):
		lo, hi = 0, 1
	case p.peek() == '{':
		save := p.i
		p.i++
		n, any := p.number()
		if !any {
			p.i = save
			return
		}
		lo, hi = n, n
		if p.eat(",") {
			if hi, any = p.number(); !any {
				hi = inf
			}
		}
		if !p.eat("}") {
			p.i = save
			return
		}
		if hi < lo {
			panic(regexError("numbers out of order in {} quantifier"))
		}
	default:
		return
	}
	return lo, hi, !p.eat("?"), true
}

func (p *rparser) number() (n int, ok bool) {
	for p.peek() >= '0' && p.peek() <= '9' {
		n = min(n*10+int(p.peek()-'0'), 1<<30)
		p.i++
		ok = true
	}
	return
}

func repeat(m matcher, lo, hi int, greedy bool, g0, g1 int) matcher {
	var loop func(s *rstate, i, n int, k cont) bool
	loop = func(s *rstate, i, n int, k cont) bool {
		if n >= hi {
			return k(s, i)
		}
		try := func() bool {
			var saved []int
			if g1 > g0 { // captures reset on each iteration
				saved = append(saved, s.caps[2*g0:2*g1]...)
				for c := 2 * g0; c < 2*g1; c++ {
					s.caps[c] = -1
				}
			}
			if m(s, i, func(s *rstate, j int) bool {
				if j == i && n >= lo { // no progress: stop looping
					return false
				}
				return loop(s, j, n+1, k)
			}) {
				return true
			}
			if saved != nil {
				copy(s.caps[2*g0:], saved)
			}
			return false
		}
		s.tick()
		if n < lo {
			return try()
		}
		if greedy {
			return try() || k(s, i)
		}
		return k(s, i) || try()
	}
	return func(s *rstate, i int, k cont) bool { return loop(s, i, 0, k) }
}

// repeatSet is the common case of a repeated single code unit.
func repeatSet(set charSet, lo, hi int, greedy bool) matcher {
	return func(s *rstate, i int, k cont) bool {
		n := 0
		if greedy {
			for n < hi && i+n < len(s.in) && set(rune(s.in[i+n])) {
				n++
			}
			for ; n >= lo; n-- {
				s.tick()
				if k(s, i+n) {
					return true
				}
			}
			return false
		}
		for n < lo {
			if i+n >= len(s.in) || !set(rune(s.in[i+n])) {
				return false
			}
			n++
		}
		for {
			s.tick()
			if k(s, i+n) {
				return true
			}
			if n >= hi || i+n >= len(s.in) || !set(rune(s.in[i+n])) {
				return false
			}
			n++
		}
	}
}

type regexBudget struct{}

// tick bounds catastrophic backtracking.
func (s *rstate) tick() {
	if s.steps++; s.steps > 50_000_000 {
		panic(regexBudget{})
	}
}

func (p *rparser) group() (m matcher, quantifiable bool) {
	look := func(neg, behind bool) matcher {
		old := p.back
		p.back = behind
		in := p.alt()
		p.back = old
		p.close()
		return func(s *rstate, i int, k cont) bool {
			saved := append([]int(nil), s.caps...)
			ok := in(s, i, func(*rstate, int) bool { return true })
			if neg {
				copy(s.caps, saved)
				return !ok && k(s, i)
			}
			if ok && k(s, i) {
				return true
			}
			copy(s.caps, saved)
			return false
		}
	}
	switch {
	case p.eat("?:"):
		m = p.alt()
		p.close()
		return m, true
	case p.eat("?="):
		return look(false, false), !p.re.unicode
	case p.eat("?!"):
		return look(true, false), !p.re.unicode
	case p.eat("?<="):
		return look(false, true), false
	case p.eat("?<!"):
		return look(true, true), false
	}
	name := ""
	if p.eat("?") {
		if !p.eat("<") {
			panic(regexError("Invalid group"))
		}
		name = p.groupName()
		if _, dup := p.re.nameIdx[name]; dup {
			panic(regexError("Duplicate capture group name"))
		}
		p.re.nameIdx[name] = p.re.groups
	}
	g := p.re.groups
	p.re.groups++
	p.re.names = append(p.re.names, name)
	in := p.alt()
	p.close()
	back := p.back
	return func(s *rstate, i int, k cont) bool {
		return in(s, i, func(s *rstate, j int) bool {
			a, b := s.caps[2*g], s.caps[2*g+1]
			s.caps[2*g], s.caps[2*g+1] = i, j
			if back {
				s.caps[2*g], s.caps[2*g+1] = j, i
			}
			if k(s, j) {
				return true
			}
			s.caps[2*g], s.caps[2*g+1] = a, b
			return false
		})
	}, true
}

func (p *rparser) groupName() string {
	start := p.i
	for p.more() && p.peek() != '>' {
		if !idPart(p.peek()) {
			panic(regexError("Invalid capture group name"))
		}
		p.i++
	}
	n := string(p.src[start:p.i])
	if n == "" || !p.eat(">") {
		panic(regexError("Invalid capture group name"))
	}
	return n
}

func (p *rparser) close() {
	if !p.eat(")") {
		panic(regexError("Unterminated group"))
	}
}

type charSet func(r rune) bool

func isLineEnd(r rune) bool { return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 }
func isWord(r rune) bool {
	return r|0x20 >= 'a' && r|0x20 <= 'z' || r >= '0' && r <= '9' || r == '_'
}
func isDigitR(r rune) bool  { return r >= '0' && r <= '9' }
func isSpaceR(r rune) bool  { return strings.ContainsRune(jsSpace, r) }
func not(s charSet) charSet { return func(r rune) bool { return !s(r) } }

func canon(r rune) rune {
	if r < 128 {
		if r >= 'a' && r <= 'z' {
			return r - 32
		}
		return r
	}
	u := unicode.ToUpper(r)
	if u < 128 {
		return r
	}
	return u
}

func (p *rparser) literal(c rune) charSet {
	if p.re.icase {
		c = canon(c)
		return func(r rune) bool { return canon(r) == c }
	}
	return func(r rune) bool { return r == c }
}

// fold makes a class case-insensitive.
func (p *rparser) fold(set charSet) charSet {
	if !p.re.icase {
		return set
	}
	return func(r rune) bool { return set(r) || set(unicode.ToLower(r)) || set(canon(r)) }
}

func (p *rparser) char(set charSet) matcher {
	set = p.fold(set)
	uni := p.re.unicode
	if p.back {
		return func(s *rstate, i int, k cont) bool {
			if i == 0 {
				return false
			}
			r, n := rune(s.in[i-1]), 1
			if uni && i > 1 && s.in[i-1]&0xfc00 == 0xdc00 && s.in[i-2]&0xfc00 == 0xd800 {
				r, n = 0x10000+(rune(s.in[i-2])-0xd800)<<10+rune(s.in[i-1])-0xdc00, 2
			}
			return set(r) && k(s, i-n)
		}
	}
	if !uni {
		return func(s *rstate, i int, k cont) bool {
			return i < len(s.in) && set(rune(s.in[i])) && k(s, i+1)
		}
	}
	return func(s *rstate, i int, k cont) bool {
		if i >= len(s.in) {
			return false
		}
		r, n := rune(s.in[i]), 1
		if r&0xfc00 == 0xd800 && i+1 < len(s.in) && s.in[i+1]&0xfc00 == 0xdc00 {
			r, n = 0x10000+(r-0xd800)<<10+rune(s.in[i+1])-0xdc00, 2
		}
		return set(r) && k(s, i+n)
	}
}

// escape handles a backslash outside a class, giving either a matcher or a
// single-character set.
func (p *rparser) escape() (matcher, charSet) {
	if !p.more() {
		panic(regexError("\\ at end of pattern"))
	}
	c := p.peek()
	switch {
	case c == 'b' || c == 'B':
		p.i++
		return func(s *rstate, i int, k cont) bool {
			a := i > 0 && isWord(rune(s.in[i-1]))
			b := i < len(s.in) && isWord(rune(s.in[i]))
			return (a != b) == (c == 'b') && k(s, i)
		}, nil
	case c >= '1' && c <= '9':
		save := p.i
		n, _ := p.number()
		total := 0 // count groups in the whole pattern
		class := false
		for i := 0; i < len(p.src); i++ {
			switch p.src[i] {
			case '\\':
				i++
			case '[':
				class = true
			case ']':
				class = false
			case '(':
				if !class && (i+1 >= len(p.src) || p.src[i+1] != '?' || i+3 < len(p.src) && p.src[i+2] == '<' && p.src[i+3] != '=' && p.src[i+3] != '!') {
					total++
				}
			}
		}
		if n <= total {
			return p.backref(func() int { return n }), nil
		}
		if p.re.unicode {
			panic(regexError("Invalid escape"))
		}
		p.i = save
		if c >= '8' {
			p.i++
			return nil, p.literal(c)
		}
		return nil, p.literal(p.octal())
	case c == 'k' && (p.re.unicode || len(p.all) > 0):
		p.i++
		if !p.eat("<") {
			panic(regexError("Invalid named reference"))
		}
		name := p.groupName()
		p.refs = append(p.refs, name)
		re := p.re
		return p.backref(func() int { return re.nameIdx[name] }), nil
	}
	if s := p.classEscape(); s != nil {
		return nil, s
	}
	return nil, p.literal(p.charEscape())
}

func (p *rparser) backref(group func() int) matcher {
	icase, back := p.re.icase, p.back
	return func(s *rstate, i int, k cont) bool {
		g := group()
		a, b := s.caps[2*g], s.caps[2*g+1]
		if a < 0 || b < 0 {
			return k(s, i)
		}
		n := b - a
		at := i
		if back {
			at = i - n
		}
		if at < 0 || at+n > len(s.in) {
			return false
		}
		for j := range n {
			x, y := rune(s.in[a+j]), rune(s.in[at+j])
			if x != y && !(icase && canon(x) == canon(y)) {
				return false
			}
		}
		if back {
			return k(s, at)
		}
		return k(s, i+n)
	}
}

func (p *rparser) octal() rune {
	v := rune(0)
	for n := 0; n < 3 && p.peek() >= '0' && p.peek() <= '7' && v*8+p.peek()-'0' < 256; n++ {
		v = v*8 + p.peek() - '0'
		p.i++
	}
	return v
}

func (p *rparser) classEscape() charSet {
	c := p.peek()
	switch c {
	case 'd':
		p.i++
		return isDigitR
	case 'D':
		p.i++
		return not(isDigitR)
	case 'w':
		p.i++
		return isWord
	case 'W':
		p.i++
		return not(isWord)
	case 's':
		p.i++
		return isSpaceR
	case 'S':
		p.i++
		return not(isSpaceR)
	case 'p', 'P':
		if !p.re.unicode {
			return nil
		}
		p.i++
		if !p.eat("{") {
			panic(regexError("Invalid property name"))
		}
		start := p.i
		for p.more() && p.peek() != '}' {
			p.i++
		}
		s := unicodeProperty(string(p.src[start:p.i]))
		if s == nil || !p.eat("}") {
			panic(regexError("Invalid property name"))
		}
		if c == 'P' {
			return not(s)
		}
		return s
	}
	return nil
}

func unicodeProperty(name string) charSet {
	if _, v, ok := strings.Cut(name, "="); ok {
		name = v
	}
	switch name {
	case "Any":
		return func(rune) bool { return true }
	case "ASCII":
		return func(r rune) bool { return r < 128 }
	case "Alphabetic", "Alpha":
		return func(r rune) bool {
			return unicode.IsLetter(r) || unicode.Is(unicode.Other_Alphabetic, r) || unicode.Is(unicode.Nl, r)
		}
	case "Uppercase":
		return unicode.IsUpper
	case "Lowercase":
		return unicode.IsLower
	case "White_Space":
		return unicode.IsSpace
	case "Emoji", "Emoji_Presentation", "Extended_Pictographic":
		return func(r rune) bool {
			return r >= 0x1f300 && r <= 0x1faff || r >= 0x2600 && r <= 0x27bf || r >= 0x1f1e6 && r <= 0x1f1ff || name == "Emoji" && (isDigitR(r) || r == '#' || r == '*') || r == 0x2b50 || r == 0x2b55
		}
	}
	long := map[string]string{"Letter": "L", "Lowercase_Letter": "Ll", "Uppercase_Letter": "Lu", "Titlecase_Letter": "Lt", "Mark": "M", "Number": "N",
		"Decimal_Number": "Nd", "Punctuation": "P", "Symbol": "S", "Separator": "Z", "Space_Separator": "Zs", "Other": "C", "Control": "Cc"}
	if s := long[name]; s != "" {
		name = s
	}
	t := unicode.Categories[name]
	if t == nil {
		t = unicode.Scripts[name]
	}
	if t == nil {
		t = unicode.Properties[name]
	}
	if t == nil {
		return nil
	}
	return func(r rune) bool { return unicode.Is(t, r) }
}

func (p *rparser) hex(n int) (rune, bool) {
	if p.i+n > len(p.src) {
		return 0, false
	}
	v := rune(0)
	for _, c := range p.src[p.i : p.i+n] {
		if c > 127 || hexVal(byte(c)) < 0 {
			return 0, false
		}
		v = v*16 + rune(hexVal(byte(c)))
	}
	p.i += n
	return v, true
}

// charEscape reads an escape that denotes one character.
func (p *rparser) charEscape() rune {
	c := p.src[p.i]
	p.i++
	switch c {
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	case 'v':
		return '\v'
	case 'f':
		return '\f'
	case '0', '1', '2', '3', '4', '5', '6', '7':
		p.i--
		return p.octal()
	case 'c':
		if l := p.peek(); l|0x20 >= 'a' && l|0x20 <= 'z' {
			p.i++
			return l & 31
		}
		p.i--
		return '\\'
	case 'x':
		if v, ok := p.hex(2); ok {
			return v
		}
	case 'u':
		if p.re.unicode && p.eat("{") {
			v := rune(0)
			for p.more() && p.peek() != '}' {
				d := hexVal(byte(p.peek()))
				if d < 0 || v > 0x10ffff {
					panic(regexError("Invalid Unicode escape"))
				}
				v = v*16 + rune(d)
				p.i++
			}
			p.i++
			return v
		}
		if v, ok := p.hex(4); ok {
			if p.re.unicode && v&0xfc00 == 0xd800 && p.eat("\\u") {
				if w, ok := p.hex(4); ok && w&0xfc00 == 0xdc00 {
					return 0x10000 + (v-0xd800)<<10 + w - 0xdc00
				}
				p.i -= 2
			}
			return v
		}
	}
	if p.re.unicode && (idPart(c) || c > 127) {
		panic(regexError("Invalid escape"))
	}
	return c
}

func (p *rparser) class() charSet {
	neg := p.eat("^")
	var sets []charSet
	type rng struct{ lo, hi rune }
	var ranges []rng
	atom := func() (rune, charSet) {
		if p.peek() != '\\' {
			r := p.peek()
			p.i++
			return r, nil
		}
		p.i++
		if !p.more() {
			panic(regexError("\\ at end of pattern"))
		}
		if s := p.classEscape(); s != nil {
			return 0, s
		}
		if p.peek() == 'b' {
			p.i++
			return '\b', nil
		}
		if p.peek() == '-' {
			p.i++
			return '-', nil
		}
		return p.charEscape(), nil
	}
	for {
		if !p.more() {
			panic(regexError("Unterminated character class"))
		}
		if p.eat("]") {
			break
		}
		lo, s := atom()
		if p.peek() == '-' && p.i+1 < len(p.src) && p.src[p.i+1] != ']' {
			save := p.i
			p.i++
			hi, s2 := atom()
			if s == nil && s2 == nil {
				if hi < lo {
					panic(regexError("Range out of order in character class"))
				}
				ranges = append(ranges, rng{lo, hi})
				continue
			}
			p.i = save
		}
		if s != nil {
			sets = append(sets, s)
		} else {
			ranges = append(ranges, rng{lo, lo})
		}
	}
	icase := p.re.icase
	in := func(r rune) bool {
		for _, g := range ranges {
			if r >= g.lo && r <= g.hi {
				return true
			}
		}
		for _, s := range sets {
			if s(r) {
				return true
			}
		}
		return false
	}
	// Precompute the Latin-1 range.
	var table [256]bool
	for r := range table {
		c := rune(r)
		table[r] = in(c) || icase && (in(unicode.ToLower(c)) || in(canon(c)))
	}
	return func(r rune) bool {
		ok := false
		if r < 256 {
			ok = table[r]
		} else {
			ok = in(r) || icase && (in(unicode.ToLower(r)) || in(canon(r)))
		}
		return ok != neg
	}
}
