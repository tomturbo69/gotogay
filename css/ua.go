package css

// uaSheet is the default style sheet, based on the rendering section of the
// HTML standard.
const uaSheet = `
html, address, blockquote, body, dd, div, dl, dt, fieldset, form, h1, h2, h3, h4, h5, h6, ol, p, ul, center, dir,
menu, pre, hr, article, aside, footer, header, hgroup, main, nav, section, search, figure, figcaption, details,
summary, optgroup, option, legend, dialog, listing, frameset, frame { display: block }
[hidden], area, base, datalist, head, link, meta, noembed, noframes, param, script, style, template, title, noscript,
source, track, input[type=hidden] { display: none }
body { margin: 8px }
p, blockquote, figure, listing, pre, dl, ul, ol, menu, dir { margin-top: 1em; margin-bottom: 1em }
:is(ul, ol, menu, dir, dl) :is(ul, ol, menu, dir, dl) { margin-top: 0; margin-bottom: 0 }
blockquote, figure { margin-left: 40px; margin-right: 40px }
address, cite, dfn, em, i, var { font-style: italic }
th { font-weight: bold }
b, strong { font-weight: bolder }
code, kbd, samp, pre, tt, listing { font-family: monospace; font-size: 13px }
:is(code, kbd, samp, tt) { font-size: 0.8125em }
pre :is(code, kbd, samp, tt) { font-size: 1em }
pre, listing { white-space: pre }
h1 { font-size: 2em; margin: 0.67em 0; font-weight: bold }
h2 { font-size: 1.5em; margin: 0.83em 0; font-weight: bold }
h3 { font-size: 1.17em; margin: 1em 0; font-weight: bold }
h4 { margin: 1.33em 0; font-weight: bold }
h5 { font-size: 0.83em; margin: 1.67em 0; font-weight: bold }
h6 { font-size: 0.67em; margin: 2.33em 0; font-weight: bold }
small { font-size: smaller } big { font-size: larger }
sub, sup { font-size: smaller; line-height: normal } sub { vertical-align: sub } sup { vertical-align: super }
u, ins { text-decoration: underline } s, strike, del { text-decoration: line-through }
abbr[title] { text-decoration: underline dotted }
mark { background: yellow; color: black }
nobr { white-space: nowrap }
center { text-align: -webkit-center }
hr { color: gray; border: 1px inset; margin: 0.5em auto; height: 0; box-sizing: content-box }
a:any-link { color: #0000ee; text-decoration: underline; cursor: pointer }
a:any-link:active { color: #ff0000 }
ul, ol, menu, dir { padding-left: 40px }
ul, menu, dir { list-style-type: disc } ol { list-style-type: decimal }
ul ul, ol ul { list-style-type: circle }
:is(ul, ol) :is(ul, ol) ul { list-style-type: square }
li { display: list-item }
dd { margin-left: 40px }
q::before { content: open-quote } q::after { content: close-quote }
::marker { font-variant-caps: normal }
table { display: table; border-spacing: 2px; border-collapse: separate; box-sizing: border-box; text-indent: 0 }
caption { display: table-caption; text-align: center }
thead { display: table-header-group; vertical-align: middle } tbody { display: table-row-group; vertical-align: middle }
tfoot { display: table-footer-group; vertical-align: middle }
tr { display: table-row; vertical-align: inherit }
td, th { display: table-cell; padding: 1px; vertical-align: inherit } th { text-align: center }
colgroup { display: table-column-group } col { display: table-column }
img, video, canvas, iframe, svg, embed, object { display: inline-block }
img, video { object-fit: fill }
iframe { border: 2px inset; width: 300px; height: 150px }
input, select, button, textarea { display: inline-block; font: 13.3333px sans-serif; color: fieldtext;
  letter-spacing: normal; word-spacing: normal; line-height: normal; text-transform: none; text-indent: 0;
  text-align: start; text-shadow: none; margin: 0; box-sizing: border-box; cursor: default }
input, textarea, select { background-color: field; border: 1px solid #767676; border-radius: 2px }
input { padding: 1px 2px; cursor: text; width: 170px; overflow: hidden }
input[type=search] { padding: 1px 4px }
textarea { padding: 2px; white-space: pre-wrap; overflow-wrap: break-word; overflow: auto; cursor: text; font-family: monospace;
  width: 182px; height: 36px; resize: both }
select { padding: 1px 18px 1px 4px; white-space: pre; overflow: hidden }
button, input:is([type=button], [type=submit], [type=reset]) { background-color: buttonface; color: buttontext;
  border: 1px solid #767676; border-radius: 3px; padding: 2px 7px; text-align: center; white-space: pre; cursor: default; width: auto }
button { white-space: inherit }
button:hover, input:is([type=button], [type=submit], [type=reset]):hover { background-color: #e5e5e5 }
button:active, input:is([type=button], [type=submit], [type=reset]):active { background-color: #f5f5f5 }
input:is([type=checkbox], [type=radio]) { width: 13px; height: 13px; margin: 3px 3px 3px 4px; padding: 0; border: 0; cursor: default;
  background: transparent; vertical-align: baseline }
input[type=radio] { margin: 3px 3px 0 5px }
input[type=range] { width: 129px; height: 16px; margin: 2px; padding: 0; border: 0; cursor: default; background: transparent }
input[type=color] { width: 44px; height: 23px; padding: 4px; cursor: default; background-color: buttonface }
input[type=file] { border: 0; background: transparent; width: 250px; cursor: default }
input[type=image] { border: 0; padding: 0; width: auto }
:is(input, select, textarea, button):disabled { color: #6d6d6d; border-color: #c5c5c5; background-color: #f8f8f8 }
input::placeholder, textarea::placeholder { color: #757575 }
:is(a, button, input, textarea, select, summary, [tabindex]):focus-visible { outline: 2px solid #1a73e8 }
fieldset { margin: 0 2px; border: 2px groove #c0c0c0; padding: 0.35em 0.75em 0.625em; min-width: min-content }
legend { padding: 0 2px }
progress, meter { display: inline-block; width: 160px; height: 16px; vertical-align: -3px; box-sizing: border-box; border-radius: 8px;
  overflow: hidden; background: #efefef; border: 1px solid #b2b2b2 }
details > summary { display: list-item; list-style: inside disclosure-closed; cursor: default }
details[open] > summary { list-style-type: disclosure-open }
details:not([open]) > :not(summary) { display: none }
summary { display: block }
dialog { position: absolute; left: 0; right: 0; width: fit-content; height: fit-content; margin: auto; border: 2px solid; padding: 1em;
  background-color: white; color: black }
dialog:not([open]) { display: none }
dialog:modal { position: fixed; top: 0; bottom: 0; max-width: calc(100% - 38px); max-height: calc(100% - 38px); overflow: auto; z-index: 2147483000 }
optgroup { font-weight: bold } optgroup option { padding-left: 1em; font-weight: normal }
ruby { display: inline } rt { font-size: 50%; display: inline } rp { display: none }
`
