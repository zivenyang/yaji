package preview

import (
	"strings"
	"testing"
)

func TestRewriteHTMLInjectsBaseAndPrefixesRootURLs(t *testing.T) {
	in := `<!doctype html><html><head><title>x</title><base href="/old/"><link rel="stylesheet" href="/assets/app.css"><script src="/assets/app.js"></script></head><body><a href="/settings">s</a><img src="/img/a.png" srcset="/img/a.png 1x, /img/b.png 2x"><a href="https://example.com/x">x</a></body></html>`
	out := string(rewriteHTML([]byte(in), "/pv/tk"))
	if strings.Contains(out, `href="/old/"`) || strings.Count(strings.ToLower(out), "<base") != 1 {
		t.Fatalf("应清理旧 base 并只注入一个 base：%s", out)
	}
	for _, want := range []string{
		`<base href="/pv/tk/">`,
		`href="/pv/tk/assets/app.css"`,
		`src="/pv/tk/assets/app.js"`,
		`href="/pv/tk/settings"`,
		`src="/pv/tk/img/a.png"`,
		`srcset="/pv/tk/img/a.png 1x, /pv/tk/img/b.png 2x"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺少重写结果 %q：%s", want, out)
		}
	}
	if !strings.Contains(out, `href="https://example.com/x"`) {
		t.Fatalf("外部链接不应改写：%s", out)
	}
}

func TestRewriteHTMLIsIdempotentForAlreadyPrefixedURLs(t *testing.T) {
	in := `<head><script src="/pv/tk/assets/app.js"></script></head>`
	once := string(rewriteHTML([]byte(in), "/pv/tk"))
	twice := string(rewriteHTML([]byte(once), "/pv/tk"))
	if once != twice {
		t.Fatalf("重复重写不应叠加前缀：\nonce=%s\ntwice=%s", once, twice)
	}
}

func TestRewriteCSSPrefixesRootURLs(t *testing.T) {
	in := `@import "/base.css"; body{background:url(/img/bg.png)} .x{background:url('/img/y.png')} .y{background:url(../local.png)}`
	out := string(rewriteCSS([]byte(in), "/pv/tk"))
	for _, want := range []string{`@import "/pv/tk/base.css"`, `url(/pv/tk/img/bg.png)`, `url('/pv/tk/img/y.png')`, `url(../local.png)`} {
		if !strings.Contains(out, want) {
			t.Fatalf("CSS 重写缺少 %q：%s", want, out)
		}
	}
}

func TestContentTypesAndRootPrefix(t *testing.T) {
	for ct, want := range map[string]bool{
		"text/html; charset=utf-8": true,
		"application/xhtml+xml":    true,
		"text/css; charset=utf-8":  false,
	} {
		if got := isHTMLContentType(ct); got != want {
			t.Fatalf("isHTMLContentType(%q)=%v，期望 %v", ct, got, want)
		}
	}
	if !isCSSContentType("text/css; charset=utf-8") {
		t.Fatalf("CSS 类型识别失败")
	}
	if got := rewriteRootURL("//cdn.example/x.js", "/pv/tk"); got != "//cdn.example/x.js" {
		t.Fatalf("协议相对 URL 不应改写：%s", got)
	}
	if got := rewriteRootURL("/", "/pv/tk"); got != "/pv/tk/" {
		t.Fatalf("根路径改写错误：%s", got)
	}
}

func TestRewriteHTMLDoesNotTouchInlineScriptOrStyleText(t *testing.T) {
	in := `<head><script>const src = "/not-an-attribute"; const href = "/also-not";</script><style>.x{background:url(/inline.png)}</style></head><body><script src="/app.js"></script></body>`
	out := string(rewriteHTML([]byte(in), "/pv/tk"))
	if !strings.Contains(out, `const src = "/not-an-attribute"`) || !strings.Contains(out, `const href = "/also-not"`) {
		t.Fatalf("内联脚本文本不应被当作属性改写：%s", out)
	}
	if !strings.Contains(out, `url(/inline.png)`) {
		t.Fatalf("内联样式不应被 HTML 属性扫描器改写：%s", out)
	}
	if !strings.Contains(out, `src="/pv/tk/app.js"`) {
		t.Fatalf("script 标签的 src 属性仍应改写：%s", out)
	}
}

func TestInjectHostShimBeforeAuthorScriptAndIdempotent(t *testing.T) {
	in := `<html><head><title>x</title><script src="/app.js"></script></head></html>`
	once := string(injectHostShim([]byte(in)))
	if !strings.Contains(once, `id="yaji-cookie-shim"`) || !strings.Contains(once, `Object.defineProperty(Document.prototype,"cookie"`) {
		t.Fatalf("host 模式应注入 cookie shim：%s", once)
	}
	if strings.Index(once, "yaji-cookie-shim") > strings.Index(once, `src="/app.js"`) {
		t.Fatalf("cookie shim 必须在作者脚本之前：%s", once)
	}
	twice := string(injectHostShim([]byte(once)))
	if once != twice || strings.Count(twice, `id="yaji-cookie-shim"`) != 1 {
		t.Fatalf("shim 注入必须幂等：%s", twice)
	}
}

func TestInjectPathShimBeforeAuthorScriptAndIdempotent(t *testing.T) {
	in := `<html><head><script src="/app.js"></script></head></html>`
	once := string(injectPathShim([]byte(in)))
	if !strings.Contains(once, `id="yaji-path-shim"`) || !strings.Contains(once, `Object.defineProperty(window,"localStorage"`) {
		t.Fatalf("path 模式应注入 storage/cookie shim：%s", once)
	}
	if strings.Index(once, "yaji-path-shim") > strings.Index(once, `src="/app.js"`) {
		t.Fatalf("path shim 必须在作者脚本之前：%s", once)
	}
	twice := string(injectPathShim([]byte(once)))
	if once != twice || strings.Count(twice, `id="yaji-path-shim"`) != 1 {
		t.Fatalf("path shim 注入必须幂等：%s", twice)
	}
}
