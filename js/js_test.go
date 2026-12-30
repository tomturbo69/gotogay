package js

import (
	"strings"
	"testing"
	"time"
)

// eval runs src and returns the string form of its completion value, or the
// thrown error. Jobs run afterwards; a global "out" array is then preferred.
func eval(t *testing.T, src string) string {
	t.Helper()
	rt := New()
	v, err := rt.Run(src, "test.js")
	if err != nil {
		return "!" + err.Error()
	}
	rt.RunJobs(func(err error) { t.Error(err) })
	if o := rt.Global.Get(rt, "out"); o.k == KObject {
		v = rt.Call(o.Object().Get(rt, "join"), o, Str(" "))
	}
	s := ""
	if err := rt.Try(func() { s = rt.ToString(v) }); err != nil {
		return "!" + err.Error()
	}
	return s
}

var cases = []struct{ name, src, want string }{
	{"arith", `1+2*3-4/2%3`, "5"},
	{"pow", `2**3**2 + (-2)**2`, "516"},
	{"concat", `1+"2"+3`, "123"},
	{"bits", `(5&3)|(8^2)<<1 >>>0`, "21"},
	{"shift", `-1>>>28`, "15"},
	{"cmp", `[1<2,"a"<"b","10"<9,null>=0,undefined==null,NaN!=NaN]`, "true,true,false,true,true,true"},
	{"numfmt", `[1e21,1e-7,0.1+0.2,123456789012345680000,-0,1/3,5e-324]`, "1e+21,1e-7,0.30000000000000004,123456789012345680000,0,0.3333333333333333,5e-324"},
	{"literals", `[0xff,0b101,0o17,1_000,.5,5.]`, "255,5,15,1000,0.5,5"},
	{"typeof", `[typeof 1,typeof "",typeof null,typeof undefined,typeof zz,typeof (()=>1),typeof Symbol(),typeof {}]`, "number,string,object,undefined,undefined,function,symbol,object"},
	{"logic", `[null??1,0||2,1&&3,0??4]`, "1,2,3,0"},
	{"logassign", `let a=null,b=0,c=1; a??=5;b||=6;c&&=7;[a,b,c]`, "5,6,7"},
	{"closure", `let f=[];for(let i=0;i<3;i++)f.push(()=>i);f.map(g=>g())`, "0,1,2"},
	{"varclosure", `var f=[];for(var i=0;i<3;i++)f.push(()=>i);f.map(g=>g())`, "3,3,3"},
	{"counter", `function mk(){let n=0;return{inc(){return ++n},get n(){return n}}};const c=mk();c.inc();c.inc();c.n`, "2"},
	{"hoist", `f();function f(){return 1};typeof f+typeof v;var v=1;f()`, "1"},
	{"tdz", `try{x;let x=1}catch(e){e.name+": "+e.message}`, "ReferenceError: Cannot access 'x' before initialization"},
	{"const", `const a=1;try{a=2}catch(e){e.message}`, "Assignment to constant variable."},
	{"destruct", `const {a,b:{c=5,...r},...s}={a:1,b:{d:2,e:3},f:4};const [x,,y=9,...z]=[1,2,undefined,4,5];JSON.stringify([a,c,r,s,x,y,z])`, `[1,5,{"d":2,"e":3},{"f":4},1,9,[4,5]]`},
	{"swap", `let a=1,b=2;[a,b]=[b,a];({a,x:b=7}={a:a+10});[a,b]`, "12,7"},
	{"params", `function f(a,b=a+1,...c){return [a,b,c.length,arguments.length,f.length]};f(1,undefined,3,4)`, "1,2,2,4,1"},
	{"spread", `Math.max(...[1,5,3],...new Set([9,2]))+[...'añ😀'].length`, "12"},
	{"template", "let a=3;`x${a+1}y${`n${a}`}`", "x4yn3"},
	{"tagged", "function t(s,...v){return s.raw.join('|')+v.join()};t`a\\n${1}b${2}`", `a\n|b|1,2`},
	{"optional", `const o={a:{b(){return this.c},c:4}};[o?.a?.b(),o.z?.b.c.d(),o.z?.[1],o.q?.()]`, "4,,,"},
	{"class", `class A{#p=1;static s=2;static #q=3;constructor(x){this.x=x}get p(){return this.#p}set p(v){this.#p=v}static q(){return A.#q}m(){return 'A'+this.x}has(o){return #p in o}}
	class B extends A{y=this.x+1;constructor(){super(5)}m(){return super.m()+'B'}}
	const b=new B;b.p=8;[b.m(),b.y,b.p,B.s,A.q(),b.has(b),b.has({}),b instanceof A,B.name]`, "A5B,6,8,2,3,true,false,true,B"},
	{"classext", `class L extends Array{last(){return this[this.length-1]}};const l=new L();l.push(1,2);class E extends Error{constructor(m){super(m);this.name='E'}};[l.last(),l.length,l instanceof L,String(new E('q')),new E instanceof Error]`, "2,2,true,E: q,true"},
	{"staticblock", `class A{static x;static{this.x=4}};A.x`, "4"},
	{"newtarget", `function F(){return new.target===F?void(this.a=1):2};[new F().a,F()]`, "1,2"},
	{"proto", `function P(n){this.n=n};P.prototype.hi=function(){return 'hi '+this.n};function C(n){P.call(this,n)};C.prototype=Object.create(P.prototype);C.prototype.constructor=C;[new C('z').hi(),new C(1) instanceof P]`, "hi z,true"},
	{"getset", `const o={_v:1,get v(){return this._v},set v(x){this._v=x*2},['k'+1]:3,__proto__:{z:9}};o.v=4;[o.v,o.k1,o.z,Object.keys(o)]`, "8,3,9,_v,v,k1"},
	{"super obj", `const a={f(){return 1}};const b={__proto__:a,f(){return super.f()+1}};b.f()`, "2"},
	{"labels", `let n=0;o:for(let i=0;i<5;i++){for(let j=0;j<5;j++){if(j==2)continue o;if(i==3)break o;n++}};n`, "6"},
	{"switch", `function f(x){switch(x){case 1:return'a';default:x='d';case 2:x+='b';break;case 3:x='c'}return x};[f(1),f(2),f(3),f(9)]`, "a,2b,c,db"},
	{"tryfin", `function f(){try{return 1}finally{o.push('f')}};const o=[];function g(){for(const x of[1,2]){try{continue}finally{o.push(x)}}};function h(){try{throw 1}catch{return 2}finally{return 3}};[f(),g(),h(),o]`, "1,,3,f,1,2"},
	{"forin", `let r=[];for(const k in {b:1,a:2,1:3,__proto__:{z:1}})r.push(k);r`, "1,b,a,z"},
	{"dowhile", `let i=0;do i++;while(i<5);i`, "5"},
	{"comma", `var a=(1,2);a`, "2"},
	{"asi", "let a=1\nlet b=2\n;[a,b]=[b,a]\nvar c=a\n++b\n;[a,b,c]", "2,2,2"},
	{"delete", `const o={a:1,b:2};delete o.a;[Object.keys(o),'a' in o]`, "b,false"},
	{"gen", `function*g(){const x=yield 1;try{yield x*2}finally{log.push('c')}};const log=[];const i=g();[i.next().value,i.next(4).value,i.return(7).value,i.next().done,log]`, "1,8,7,true,c"},
	{"gendeleg", `function*a(){yield 1;return 5};function*b(){const r=yield*a();yield r;yield*[7,8]};[...b()]`, "1,5,7,8"},
	{"geninf", `function*n(){let i=0;while(true)yield i++};const r=[];for(const x of n()){if(x>3)break;r.push(x)};r`, "0,1,2,3"},
	{"iterproto", `const o={from:1,to:4,[Symbol.iterator](){let c=this.from,t=this.to;return{next:()=>c<=t?{value:c++,done:false}:{done:true}}}};[...o]`, "1,2,3,4"},
	{"async", `var out=[];async function f(){out.push(1);await null;out.push(3);return 5};f().then(v=>out.push(v));out.push(2)`, "1 2 3 5"},
	{"asyncerr", `var out=[];(async()=>{try{await Promise.reject(new Error('x'))}catch(e){out.push(e.message)}finally{out.push('f')}})()`, "x f"},
	{"asyncgen", `var out=[];async function*g(){yield 1;yield Promise.resolve(2)};(async()=>{for await(const x of g())out.push(x);for await(const y of[Promise.resolve(3)])out.push(y)})()`, "1 2 3"},
	{"asyncyieldstar", `var out=[];async function*a(){yield 1;yield 2;return 9};async function*g(){out.push('r'+(yield*a()));yield*[3]};(async()=>{for await(const x of g())out.push(x)})()`, "1 2 r9 3"},
	{"promise", `var out=[];Promise.all([1,Promise.resolve(2)]).then(v=>out.push(v.join('+')));Promise.race([new Promise(()=>{}),Promise.resolve('r')]).then(v=>out.push(v));Promise.allSettled([Promise.reject(1)]).then(v=>out.push(v[0].status));Promise.any([Promise.reject(1),Promise.resolve(4)]).then(v=>out.push(v))`, "1+2 r rejected 4"},
	{"thenorder", `var out=[];Promise.resolve().then(()=>out.push(1)).then(()=>out.push(3));Promise.resolve().then(()=>out.push(2));queueMicrotask(()=>out.push('q'))`, "1 2 q 3"},
	{"finally", `var out=[];Promise.reject(1).finally(()=>out.push('f')).catch(e=>out.push(e))`, "f 1"},
	{"array", `const a=[3,1,2];a.sort();a.push(4);a.unshift(0);const s=a.splice(1,2,'x');[a,s,a.indexOf(4),a.includes('x'),a.slice(-2),a.concat([1],[2]).length]`, "0,x,3,4,1,2,3,true,3,4,6"},
	{"array2", `[[1,[2,[3]]].flat(Infinity),[1,2,3].reduce((a,b)=>a+b),[1,2,3].at(-1),[3,1,2].toSorted(),[1,2].flatMap(x=>[x,x*2]),Array.from({length:3},(_, i)=>i*i),[1,2,3,4].findLast(x=>x%2),[5,1,10].sort((a,b)=>a-b)].map(String).join('|')`, "1,2,3|6|3|1,2,3|1,2,2,4|0,1,4|3|1,5,10"},
	{"arrlen", `const a=[1,2,3];a.length=1;a[3]=4;[a.length,a[1],1 in a,JSON.stringify(a)]`, `4,,false,[1,null,null,4]`},
	{"sortdef", `[10,9,1,undefined,'b'].sort()`, "1,10,9,b,"},
	{"queue", `const q=[];for(let i=0;i<1000;i++)q.push(i);let s=0;while(q.length)s+=q.shift();s`, "499500"},
	{"string", `['abc'.toUpperCase(),' x '.trim(),'a-b-c'.split('-'),'abc'.slice(-2),'abcabc'.lastIndexOf('b'),'x'.padStart(3,'ab'),'ab'.repeat(2),'a,b'.replace(',',';'),'aaa'.replaceAll('a','b'),'abc'.at(-1),'é😀'.length,'😀'.codePointAt(0)]`, "ABC,x,a,b,c,bc,4,abx,abab,a;b,bbb,c,3,128512"},
	{"surrogate", `const s='😀';s[0]+s[1]===s&&s.charCodeAt(1)===0xde00&&(s.slice(0,1)+s.slice(1)).length===2`, "true"},
	{"regex", `['2024-05-06'.replace(/(\d+)-(\d+)-(\d+)/,'$3/$2/$1'),'a1b22'.match(/\d+/g),/(?<y>\d{4})/.exec('in 1999').groups.y,'aBc'.replace(/b/i,m=>'['+m+']'),'a, b,c'.split(/,\s*/),/^(?!foo)\w+$/.test('foobar'),/(?<=\$)\d+/.exec('$42')[0],/(a)|b/.exec('b')[1]]`, "06/05/2024,1,22,1999,a[B]c,a,b,c,false,42,"},
	{"regexsticky", `const r=/a/g;[r.test('aa'),r.lastIndex,r.test('aa'),r.test('aa'),r.lastIndex]`, "true,1,true,false,0"},
	{"matchall", `[...'a1b2'.matchAll(/([a-z])(\d)/g)].map(m=>m[2]+m[1]+m.index)`, "1a0,2b2"},
	{"regexuni", `[/^.$/u.test('😀'),/^.$/.test('😀'),/\p{L}+/u.exec('1éa2')[0],/\u{1F600}/u.test('😀')]`, "true,false,éa,true"},
	{"json", `JSON.stringify({a:[1,'x"\n',null,undefined,()=>1],b:undefined,c:{d:new Date(0)},e:NaN})+JSON.stringify(JSON.parse('{"a":[1,2,{"b":null}],"c":"\\u0041"}'),null,1)`, "{\"a\":[1,\"x\\\"\\n\",null,null,null],\"c\":{\"d\":\"1970-01-01T00:00:00.000Z\"},\"e\":null}{\n \"a\": [\n  1,\n  2,\n  {\n   \"b\": null\n  }\n ],\n \"c\": \"A\"\n}"},
	{"jsonerr", `try{JSON.parse('{bad')}catch(e){e.name}`, "SyntaxError"},
	{"jsonrev", `JSON.parse('{"a":1,"b":[2]}',(k,v)=>typeof v=='number'?v+1:v).b[0]`, "3"},
	{"map", `const m=new Map([[1,'a'],['1','b'],[NaN,'n']]);m.set(1,'c');const r=[];m.forEach((v,k)=>r.push(k+v));[m.size,m.get(NaN),r,[...m.keys()].length,m.delete(1),m.has(1)]`, "3,n,1c,1b,NaNn,3,true,false"},
	{"mapmut", `const s=new Set([1,2,3]);const r=[];for(const x of s){r.push(x);s.delete(2);if(x<3)s.add(x+10)};r`, "1,3,11"},
	{"weak", `const w=new WeakMap,k={};w.set(k,1);[w.get(k),w.has({}),Object.getOwnPropertySymbols(k).length]`, "1,false,0"},
	{"proxy", `const l=[];const p=new Proxy({a:1},{get(t,k,r){l.push('g:'+String(k));return Reflect.get(t,k,r)??'no'},set(t,k,v){t[k]=v*2;return true},has:()=>true,ownKeys:()=>['a','z'],deleteProperty(t,k){l.push('d'+k);return true}});p.b=4;delete p.q;[p.a,p.b,p.c,'x' in p,l]`, "1,8,no,true,dq,g:a,g:b,g:c"},
	{"proxyfn", `const f=new Proxy(function(a){return a},{apply:(t,th,a)=>t(...a)+1,construct:()=>({k:1})});[f(1),new f().k]`, "2,1"},
	{"proxyarr", `const p=new Proxy([1,2,3],{});p.push(4);[p.length,Array.isArray(p),p.map(x=>x*2)]`, "4,true,2,4,6,8"},
	{"symbol", `const s=Symbol('d');const o={[s]:1,toString(){return'o'}};[o[s],s.toString(),s.description,Object.keys(o).length,` + "`${o}`" + `,Symbol.for('a')===Symbol.for('a')]`, "1,Symbol(d),d,1,o,true"},
	{"toprim", `const o={[Symbol.toPrimitive](h){return h=='number'?1:h}};[+o,o+'',` + "`${o}`" + `]`, "1,default,string"},
	{"freeze", `'use strict';const o=Object.freeze({a:1});try{o.a=2}catch(e){e.name+Object.isFrozen(o)}`, "TypeErrortrue"},
	{"sloppyfreeze", `const o=Object.freeze([1]);o[0]=5;o[0]`, "1"},
	{"defprop", `const o={};Object.defineProperty(o,'x',{value:1});o.x=2;[o.x,Object.keys(o).length,JSON.stringify(Object.getOwnPropertyDescriptor(o,'x'))]`, `1,0,{"value":1,"writable":false,"enumerable":false,"configurable":false}`},
	{"math", `[Math.round(-0.5),Math.round(2.5),Math.sign(-3),Math.hypot(3,4),Math.max(),Math.trunc(-4.7),Math.clz32(1),Math.imul(3,4)]`, "0,3,-1,5,-Infinity,-4,31,12"},
	{"number", `[(1.005).toFixed(2),(2.5).toFixed(0),(255).toString(16),(0.5).toString(2),parseInt('12px'),parseFloat('3.14abc'),Number(''),Number('0x1f'),Number('1 2'),(1234.5678).toPrecision(6),(12345).toExponential(2),(1234567.891).toLocaleString()]`, "1.00,3,ff,0.1,12,3.14,0,31,NaN,1234.57,1.23e+4,1,234,567.891"},
	{"date", `const d=new Date(Date.UTC(2024,1,29,12));[d.toISOString(),d.getUTCDay(),new Date('2024-01-01').getTime(),new Date(2024,0,31).getMonth(),isNaN(new Date('x')),new Date(2020,11,31,23,59,60).getFullYear()]`, "2024-02-29T12:00:00.000Z,4,1704067200000,0,true,2021"},
	{"typed", `const f=new Float32Array([1.5,2]);const u=new Uint8Array(f.buffer);const c=new Uint8ClampedArray([300,-5,1.5]);u[0]=257;[f.length,u.length,u[0],c.join('/'),[...new Uint8Array([1,2]).map(x=>x*200)],new Int16Array(4).fill(7).subarray(1,3).length]`, "2,8,1,255/0/2,200,144,2"},
	{"bind", `function f(a,b){return this.x+a+b};const g=f.bind({x:1},2);[g(3),g.name,g.length]`, "6,bound f,1"},
	{"uri", `[encodeURIComponent('a b&é/'),decodeURIComponent('%C3%A9%20'),encodeURI('a b/?'),decodeURI('%2F%20')]`, "a%20b%26%C3%A9%2F,é ,a%20b/?,%2F "},
	{"err", `try{null.foo}catch(e){[e.name,e.message]}`, "TypeError,Cannot read properties of null (reading 'foo')"},
	{"notfn", `const o={};try{o.foo.bar()}catch(e){e.message};try{o.foo()}catch(e){e.message}`, "o.foo is not a function"},
	{"cause", `new Error('a',{cause:'b'}).cause`, "b"},
	{"overflow", `function f(){return f()+1};try{f()}catch(e){e.name}`, "RangeError"},
	{"this", `function f(){return this===globalThis};function g(){'use strict';return this};[f(),g()]`, "true,"},
	{"arrowthis", `const o={x:1,f(){return(()=>this.x)()}};o.f()`, "1"},
	{"iife", `(function(){return 7})()+(()=>1)()`, "8"},
	{"fnexprname", `const f=function g(n){return n?g(n-1)+1:0};f(5)+f.name`, "5g"},
	{"argsobj", `function f(){return Array.prototype.slice.call(arguments,1)};f(1,2,3)`, "2,3"},
	{"geteval", `eval('var q=3;q+1')`, "4"},
	{"newfunc", `new Function('a','b','return a*b')(3,4)`, "12"},
	{"unicodeid", `const été=1,$_=2,\u0061b=3;[été,$_,ab]`, "1,2,3"},
	{"html", "1 <!-- x\n+1", "2"},
	{"keywords", `const o={if:1,class:2,get:3,async:4,of:5};let of=o.if,async=o.class,get=1;[of,async,get,o.of]`, "1,2,1,5"},
	{"asyncarrow", `var out=[];const f=async x=>{await 0;out.push(x)};const g=async(a,b)=>out.push(a+b);f(1);g(2,3)`, "5 1"},
	{"objspread", `JSON.stringify({a:1,...{b:2,a:3},...null,...'hi'})`, `{"0":"h","1":"i","a":3,"b":2}`},
	{"iterhelpers", `[1,2,3,4].values().filter(x=>x%2).map(x=>x*3).toArray()`, "3,9"},
	{"groupby", `JSON.stringify(Object.groupBy([1,2,3],x=>x%2?'o':'e'))`, `{"o":[1,3],"e":[2]}`},
	{"instance", `class E{static[Symbol.hasInstance](x){return x==1}};[1 instanceof E,2 instanceof E]`, "true,false"},
	{"blockfn", `{function q(){return 1}};q()`, "1"},
	{"loopbig", `let s=0;for(let i=0;i<100000;i++){s=(s+i*i)%1000003};s`, "368001"},
	{"regexclass", `[/[^\w\s]/.exec('ab c!')[0],/[\]a-c]+/.exec('x]b')[0],/a{2,3}?/.exec('aaaa')[0],/(\w)\1/.exec('hello')[0],/\bfoo\b/.test('a foo b')]`, "!,]b,aa,ll,true"},
	{"closureParam", `function f(a,g=()=>a){a=5;return g()};f(1)`, "5"},
	{"catchscope", `let e=1;try{throw 2}catch(e){e=3};e`, "1"},
	{"getteronarr", `Object.entries({a:1,b:2}).map(([k,v])=>k+v)`, "a1,b2"},
	{"date local", `new Date(2024,2,5,14,3,9).toLocaleString('en-US')`, "3/5/2024, 2:03:09 PM"},
	{"syntax", `let a = ;`, "!"},
	{"syntax2", `let a;let a`, "!"},
	{"syntax3", `return 1 +`, "!"},
	{"uncaught", `throw new TypeError('boom')`, "!"},
}

func TestLanguage(t *testing.T) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic: %v", r)
				}
			}()
			got := eval(t, c.src)
			if got != c.want && !(c.want == "!" && strings.HasPrefix(got, "!")) {
				t.Errorf("%s\n got %q\nwant %q", c.src, got, c.want)
			}
		})
	}
}

func TestInterrupt(t *testing.T) {
	rt := New()
	time.AfterFunc(50*time.Millisecond, func() { rt.Interrupt("timeout") })
	if _, err := rt.Run(`try{for(;;){}}catch(e){}finally{for(;;){}}`, "x"); err == nil {
		t.Fatal("not interrupted")
	}
	rt.ClearInterrupt()
	if v, err := rt.Run(`1+1`, "x"); err != nil || v.n != 2 {
		t.Fatal(v, err)
	}
}

func FuzzRun(f *testing.F) {
	for _, c := range cases {
		f.Add(c.src)
	}
	f.Fuzz(func(t *testing.T, src string) {
		rt := New()
		tm := time.AfterFunc(200*time.Millisecond, func() { rt.Interrupt("timeout") })
		defer tm.Stop()
		if _, err := rt.Run(src, "fuzz"); err == nil {
			rt.RunJobs(func(error) {})
		}
	})
}

func BenchmarkFib(b *testing.B) {
	for b.Loop() {
		New().Run(`function fib(n){return n<2?n:fib(n-1)+fib(n-2)};fib(24)`, "b")
	}
}

func BenchmarkLoop(b *testing.B) {
	for b.Loop() {
		New().Run(`let s=0;const o={x:1};for(let i=0;i<1000000;i++){s+=i%7*o.x};s`, "b")
	}
}

func BenchmarkNew(b *testing.B) {
	for b.Loop() {
		New()
	}
}
