package firstrun

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The Secrets section renders a package's setup_guide Markdown (secrets.js mdBlock) instead of
// showing **, ## and run-together list items (staging 12-29). Runs the real script under node.
func TestSecretsGuideMarkdown(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	src, err := os.ReadFile("assets/secrets.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(src)
	js = js[strings.Index(js, "function mdInline"):strings.Index(js, "function guideNodes")]
	script := `
class N{constructor(t){this.tag=t;this.kids=[];this.text=""} append(...k){this.kids.push(...k)} set textContent(v){this.text=v} get textContent(){return this.text}}
global.document={createElement:t=>new N(t),createTextNode:t=>{const n=new N("#t");n.text=t;return n}};
const ser=n=>n.tag=="#t"?n.text:"<"+n.tag+(n.href?" "+n.href:"")+">"+n.text+n.kids.map(ser).join("")+"</"+n.tag+">";
` + js + `
const g="**Gmail**: sign in.\n\n- **Outlook**: an *app password*.\n- Proton: ` + "`Bridge`" + ` [page](https://x.test/p)\n\n## Apple\n\n1. Open it.\n2. Copy <b>x</b>\n\n[bad](javascript:alert(1))";
console.log(g.split(/\n\s*\n/).map(b=>mdBlock(b.trim()).map(ser).join("")).join("|"));`
	out, err := exec.Command(nodeBin, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := "<p><strong>Gmail</strong>: sign in.</p>|" +
		"<ul><li><strong>Outlook</strong>: an <em>app password</em>.</li><li>Proton: <code>Bridge</code> <a https://x.test/p>page</a></li></ul>|" +
		"<h4>Apple</h4>|<ol><li>Open it.</li><li>Copy <b>x</b></li></ol>|<p>[bad](javascript:alert(1))</p>"
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
