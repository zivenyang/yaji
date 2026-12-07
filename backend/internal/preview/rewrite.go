package preview

import (
	"html"
	"mime"
	"regexp"
	"strings"
)

var (
	htmlURLAttr    = regexp.MustCompile(`(?is)(\s(?:src|href|poster|data)\s*=\s*)(["'])(/[^"'<>]*)(["'])`)
	htmlSrcsetAttr = regexp.MustCompile(`(?is)(\s(?:srcset|imagesrcset)\s*=\s*)(["'])([^"']*)(["'])`)
	cssURL         = regexp.MustCompile(`(?is)(url\(\s*)(["']?)(/[^'")\s]+)(["']?)(\s*\))`)
	cssImport      = regexp.MustCompile(`(?is)(@import\s+)(["'])(/[^'"]+)(["'])`)
)

// previewBasePath is the path-mode mount point. The preview runtime serves the
// siteRoot at this prefix; injected <base> and rewritten root URLs both use it.
func previewBasePath(ticket string) string {
	return "/pv/" + ticket
}

// rewriteHTML adapts an untrusted HTML document for path-mode hosting:
// it removes any author-supplied base tag, injects the platform base, and
// prefixes root-relative asset/navigation URLs with the ticket mount point.
// It walks tags and skips script/style/textarea/title content so inline source
// strings are not mistaken for markup attributes. It does not sanitize script
// content; CSP/sandbox remains the enforcement boundary.
func rewriteHTML(body []byte, basePath string) []byte {
	if basePath == "" {
		return body
	}
	baseTag := `<base href="` + html.EscapeString(strings.TrimRight(basePath, "/")+"/") + `">`
	text := string(body)
	var out strings.Builder
	injected := false
	for i := 0; i < len(text); {
		rel := strings.IndexByte(text[i:], '<')
		if rel < 0 {
			out.WriteString(text[i:])
			break
		}
		lt := i + rel
		out.WriteString(text[i:lt])
		if strings.HasPrefix(text[lt:], "<!--") {
			closeComment := strings.Index(text[lt+4:], "-->")
			if closeComment < 0 {
				out.WriteString(text[lt:])
				break
			}
			end := lt + 4 + closeComment + 3
			out.WriteString(text[lt:end])
			i = end
			continue
		}
		end := htmlTagEnd(text, lt)
		if end < 0 {
			out.WriteString(text[lt:])
			break
		}
		tag := text[lt : end+1]
		lower := strings.ToLower(tag)
		if strings.HasPrefix(lower, "</") || strings.HasPrefix(lower, "<!") || strings.HasPrefix(lower, "<?") {
			out.WriteString(tag)
			i = end + 1
			continue
		}
		name := htmlTagName(lower)
		if name == "base" {
			i = end + 1
			continue
		}
		out.WriteString(rewriteTag(tag, basePath))
		i = end + 1
		if name == "head" && !injected {
			out.WriteString(baseTag)
			injected = true
		}
		if name == "script" || name == "style" || name == "textarea" || name == "title" {
			closeTag := "</" + name
			closeRel := strings.Index(strings.ToLower(text[i:]), closeTag)
			if closeRel < 0 {
				out.WriteString(text[i:])
				i = len(text)
				break
			}
			closeAt := i + closeRel
			out.WriteString(text[i:closeAt])
			i = closeAt
		}
	}
	if !injected {
		text = baseTag + out.String()
	} else {
		text = out.String()
	}
	return []byte(text)
}

func rewriteTag(tag, basePath string) string {
	tag = htmlURLAttr.ReplaceAllStringFunc(tag, func(match string) string {
		parts := htmlURLAttr.FindStringSubmatch(match)
		if len(parts) != 5 {
			return match
		}
		return parts[1] + parts[2] + rewriteRootURL(parts[3], basePath) + parts[4]
	})
	return htmlSrcsetAttr.ReplaceAllStringFunc(tag, func(match string) string {
		parts := htmlSrcsetAttr.FindStringSubmatch(match)
		if len(parts) != 5 {
			return match
		}
		return parts[1] + parts[2] + rewriteSrcset(parts[3], basePath) + parts[4]
	})
}

func htmlTagEnd(text string, start int) int {
	var quote byte
	for i := start + 1; i < len(text); i++ {
		switch text[i] {
		case '\'', '"':
			if quote == 0 {
				quote = text[i]
			} else if quote == text[i] {
				quote = 0
			}
		case '>':
			if quote == 0 {
				return i
			}
		}
	}
	return -1
}

func htmlTagName(lower string) string {
	if len(lower) < 2 || lower[0] != '<' {
		return ""
	}
	end := 1
	for end < len(lower) && lower[end] != ' ' && lower[end] != '\t' && lower[end] != '\r' && lower[end] != '\n' && lower[end] != '>' && lower[end] != '/' {
		end++
	}
	return lower[1:end]
}

// rewriteCSS prefixes root-relative url() and @import targets with the ticket
// mount point. Relative CSS URLs keep working under the injected <base> root
// mapping without rewriting.
func rewriteCSS(body []byte, basePath string) []byte {
	if basePath == "" {
		return body
	}
	text := cssURL.ReplaceAllStringFunc(string(body), func(match string) string {
		parts := cssURL.FindStringSubmatch(match)
		if len(parts) != 6 {
			return match
		}
		return parts[1] + parts[2] + rewriteRootURL(parts[3], basePath) + parts[4] + parts[5]
	})
	text = cssImport.ReplaceAllStringFunc(text, func(match string) string {
		parts := cssImport.FindStringSubmatch(match)
		if len(parts) != 5 {
			return match
		}
		return parts[1] + parts[2] + rewriteRootURL(parts[3], basePath) + parts[4]
	})
	return []byte(text)
}

func rewriteSrcset(value, basePath string) string {
	candidates := strings.Split(value, ",")
	for i, candidate := range candidates {
		fields := strings.Fields(candidate)
		if len(fields) == 0 {
			continue
		}
		fields[0] = rewriteRootURL(fields[0], basePath)
		candidates[i] = strings.Join(fields, " ")
	}
	return strings.Join(candidates, ", ")
}

func rewriteRootURL(value, basePath string) string {
	if !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") {
		return value
	}
	base := strings.TrimRight(basePath, "/")
	if value == "/" {
		return base + "/"
	}
	if value == base || strings.HasPrefix(value, base+"/") {
		return value
	}
	return base + value
}

func isHTMLContentType(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mt = strings.TrimSpace(strings.Split(ct, ";")[0])
	}
	return mt == "text/html" || mt == "application/xhtml+xml"
}

func isCSSContentType(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mt = strings.TrimSpace(strings.Split(ct, ";")[0])
	}
	return mt == "text/css"
}

const hostCookieShimID = "yaji-cookie-shim"
const hostCookieShim = `<script id="yaji-cookie-shim">(function(){try{var k="__yaji_cookie_shim";var store=sessionStorage.getItem(k)||"";Object.defineProperty(Document.prototype,"cookie",{configurable:true,get:function(){return store;},set:function(v){var pair=String(v).split(";")[0];var i=pair.indexOf("=");if(i<1)return;var name=pair.slice(0,i).trim();if(!name)return;var parts=store?store.split("; "):[];parts=parts.filter(function(x){return x.indexOf(name+"=")!==0;});var lower=String(v).toLowerCase();if(lower.indexOf("max-age=0")>=0||lower.indexOf("expires=thu, 01 jan 1970")>=0){store=parts.join("; ");}else{parts.push(pair.trim());store=parts.join("; ");}sessionStorage.setItem(k,store);}});}catch(e){}})();</script>`

// injectHostShim isolates document.cookie in host mode. Without it a work could
// set Domain=.pv.example.com cookies visible to other ticket subdomains. The
// shim is not a substitute for CSP; it prevents the normal cookie API from
// reaching the browser jar, while the preview server never sets cookies itself.
func injectHostShim(body []byte) []byte {
	return injectScriptHead(body, hostCookieShimID, hostCookieShim)
}

const pathShimID = "yaji-path-shim"
const pathShim = `<script id="yaji-path-shim">(function(){try{var m={local:Object.create(null),session:Object.create(null)};function area(n){return{getItem:function(k){k=String(k);return Object.prototype.hasOwnProperty.call(m[n],k)?m[n][k]:null;},setItem:function(k,v){m[n][String(k)]=String(v);},removeItem:function(k){delete m[n][String(k)];},clear:function(){m[n]=Object.create(null);},key:function(i){var ks=Object.keys(m[n]);return i>=0&&i<ks.length?ks[i]:null;},get length(){return Object.keys(m[n]).length;}};}var local=area("local"),session=area("session");try{Object.defineProperty(window,"localStorage",{configurable:true,get:function(){return local;}});}catch(e){}try{Object.defineProperty(window,"sessionStorage",{configurable:true,get:function(){return session;}});}catch(e){}var cookies="";try{Object.defineProperty(Document.prototype,"cookie",{configurable:true,get:function(){return cookies;},set:function(v){var pair=String(v).split(";")[0];var i=pair.indexOf("=");if(i<1)return;var name=pair.slice(0,i).trim();var parts=cookies?cookies.split("; "):[];parts=parts.filter(function(x){return x.indexOf(name+"=")!==0;});if(String(v).toLowerCase().indexOf("max-age=0")>=0){cookies=parts.join("; ");}else{parts.push(pair.trim());cookies=parts.join("; ");}}});}catch(e){}}catch(e){}})();</script>`

func injectScriptHead(body []byte, id, script string) []byte {
	text := string(body)
	if strings.Contains(text, id) {
		return body
	}
	lower := strings.ToLower(text)
	if head := strings.Index(lower, "<head"); head >= 0 {
		if close := strings.Index(text[head:], ">"); close >= 0 {
			at := head + close + 1
			return []byte(text[:at] + script + text[at:])
		}
	}
	return []byte(script + text)
}

// injectPathShim supplies memory-only Web Storage and cookie APIs for the
// opaque-origin path mode. It deliberately does not emulate IndexedDB or
// Service Workers; the UI marks path mode as a compatibility fallback.
func injectPathShim(body []byte) []byte {
	return injectScriptHead(body, pathShimID, pathShim)
}
