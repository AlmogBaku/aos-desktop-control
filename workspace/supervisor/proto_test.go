package supervisor

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseCommandGrammar(t *testing.T) {
	good := []string{
		`{"cmd":"lease","nonce":"` + n1 + `"}`, `{"cmd":"reset"}`, `{"cmd":"status"}`,
		`{"cmd":"record","action":"start","nonce":"` + n2 + `","t0":1700000000000}`, `{"cmd":"record","action":"stop"}`,
	}
	for _, g := range good {
		if _, err := ParseCommand([]byte(g)); err != nil {
			t.Errorf("%s: %v", g, err)
		}
	}
	bad := []string{
		`{"cmd":"lease"}`, `{"cmd":"lease","nonce":"short"}`, `{"cmd":"lease","nonce":"` + n1 + `","ref":"s-abcd2345"}`,
		`{"cmd":"record","action":"start","nonce":"` + n2 + `"}`, `{"cmd":"record","action":"pause"}`, `{"cmd":"exec","sh":"id"}`,
		`{"cmd":"reset","extra":1}`, `not json`, strings.Repeat("x", MaxLineBytes+1),
	}
	for _, b := range bad {
		if _, err := ParseCommand([]byte(b)); err == nil {
			t.Errorf("accepted: %.60s", b)
		}
	}
}

func dom(mut func(m map[string]any)) []byte {
	m := map[string]any{
		"v": 1, "layer": "dom", "nonce": n2, "t_browser": 1700000000123, "tab": 3, "frame_id": 0, "action": "click",
		"page": map[string]any{"top": true, "url": "https://a.example/orders/{id}", "title": "Orders"},
		"el": map[string]any{"role": "button", "name": "Save order", "tag": "button", "id": "save", "attr_name": "", "type": "submit",
			"hooks": map[string]any{"data-testid": "save-btn"}, "label": "", "text": "Save order", "href": "", "box": []any{10, 20, 80, 30}, "sensitive": false},
		"x": 12, "y": 34, "button": 0, "dpr": 1,
	}
	if mut != nil {
		mut(m)
	}
	b, _ := json.Marshal(m)
	return b
}

func TestValidateDomRecord(t *testing.T) {
	rec, err := ValidateRecord(dom(nil))
	if err != nil {
		t.Fatal(err)
	}
	if rec.Layer != "dom" || rec.Nonce != n2 {
		t.Fatal("layer/nonce")
	}
	if _, present := rec.Body["nonce"]; present {
		t.Fatal("nonce must be stripped from the forwarded body")
	}
	cases := map[string]func(m map[string]any){
		"unknown top field":   func(m map[string]any) { m["value"] = "secret" },
		"unknown el field":    func(m map[string]any) { m["el"].(map[string]any)["innerHTML"] = "<b>" },
		"bad action":          func(m map[string]any) { m["action"] = "hover" },
		"bad key":             func(m map[string]any) { m["action"] = "key"; m["key"] = "a" },
		"long text":           func(m map[string]any) { m["el"].(map[string]any)["text"] = strings.Repeat("x", 81) },
		"control char":        func(m map[string]any) { m["el"].(map[string]any)["name"] = "a‮b" },
		"sensitive with text": func(m map[string]any) { el := m["el"].(map[string]any); el["sensitive"] = true },
		"sensitive with len": func(m map[string]any) {
			el := m["el"].(map[string]any)
			el["sensitive"] = true
			delete(el, "text")
			m["value_len"] = 8
		},
		"unknown hook":          func(m map[string]any) { m["el"].(map[string]any)["hooks"] = map[string]any{"data-user": "ada"} },
		"box wrong arity":       func(m map[string]any) { m["el"].(map[string]any)["box"] = []any{1, 2} },
		"missing page":          func(m map[string]any) { delete(m, "page") },
		"page extra":            func(m map[string]any) { m["page"].(map[string]any)["html"] = "<p>" },
		"wrong version":         func(m map[string]any) { m["v"] = 2 },
		"non-finite number":     func(m map[string]any) { m["x"] = "12" },
		"option label smuggled": func(m map[string]any) { m["option"] = "Express" },
	}
	for name, mut := range cases {
		if _, err := ValidateRecord(dom(mut)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// text-as-label: a button's text is a label for every action, including Enter pressed on it;
	// text on an editable element or a non-label role is refused for every action.
	if _, err := ValidateRecord(dom(func(m map[string]any) { m["action"] = "key"; m["key"] = "Enter" })); err != nil {
		t.Errorf("text on a button under a key action: %v", err)
	}
	for name, mut := range map[string]func(m map[string]any){
		"text on textbox (key)": func(m map[string]any) {
			m["action"] = "key"
			m["key"] = "Tab"
			m["el"].(map[string]any)["role"] = "textbox"
		},
		"text on input (click)": func(m map[string]any) { m["el"].(map[string]any)["tag"] = "input" },
		"text on rowheader":     func(m map[string]any) { m["el"].(map[string]any)["role"] = "rowheader" },
		"text on textarea (type)": func(m map[string]any) {
			m["action"] = "type"
			m["kind"] = "text"
			m["el"].(map[string]any)["tag"] = "textarea"
		},
	} {
		if _, err := ValidateRecord(dom(mut)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// sensitive without text/placeholder/value_len is fine
	if _, err := ValidateRecord(dom(func(m map[string]any) {
		el := m["el"].(map[string]any)
		el["sensitive"] = true
		delete(el, "text")
	})); err != nil {
		t.Errorf("sensitive minimal: %v", err)
	}
}

func TestValidateNetAndNavAndCtl(t *testing.T) {
	net := `{"v":1,"layer":"net","nonce":"` + n2 + `","t_browser":1,"tab":1,"frame":0,"req":"7","method":"POST","type":"xmlhttprequest",
	  "url":"https://a.example/api/orders","initiator":"https://a.example/orders/new","t_start":1,"t_end":2,"status":201,
	  "req_headers":["content-type","authorization"],"resp_headers":["content-type"],"resp_type":"application/json",
	  "req_body":{"kind":"json","shape":{"customer":"string","items":[{"sku":"string"}]}},
	  "resp_body":{"kind":"json","shape":{"id":"string"}},"redirects":[{"status":302,"to":"https://a.example/x"}]}`
	if _, err := ValidateRecord([]byte(net)); err != nil {
		t.Fatalf("net: %v", err)
	}
	badNet := []string{
		strings.Replace(net, `"content-type","authorization"`, `"authorization: Bearer x"`, 1),         // header value smuggled
		strings.Replace(net, `"customer":"string"`, `"customer":"Ada"`, 1),                             // value in a shape leaf
		strings.Replace(net, `"type":"xmlhttprequest"`, `"type":"image"`, 1),                           // asset type
		strings.Replace(net, `"kind":"json","shape":{"id":"string"}`, `"kind":"json","text":"{…}"`, 1), // unknown body field
	}
	for i, b := range badNet {
		if _, err := ValidateRecord([]byte(b)); err == nil {
			t.Errorf("badNet[%d] accepted", i)
		}
	}
	nav := `{"v":1,"layer":"nav","nonce":"` + n2 + `","t_browser":1,"tab":1,"frame":0,"kind":"history","url":"https://a.example/x","transition":"link"}`
	if _, err := ValidateRecord([]byte(nav)); err != nil {
		t.Fatalf("nav: %v", err)
	}
	ctl := `{"v":1,"layer":"ctl","ack":"start","nonce":"` + n2 + `","t_browser":1700000000000}`
	if _, err := ValidateRecord([]byte(ctl)); err != nil {
		t.Fatalf("ctl: %v", err)
	}
	if _, err := ValidateRecord([]byte(`{"v":1,"layer":"ctl","ack":"pause","t_browser":1}`)); err == nil {
		t.Fatal("bad ack accepted")
	}
	if _, err := ValidateRecord([]byte(`{"v":1,"layer":"ax","t_browser":1}`)); err == nil {
		t.Fatal("unknown layer accepted")
	}
	// URL-typed fields are bounded by the URL rule (≤ 2 KiB, host ≤ 253), not the 80-code-point page-string rule.
	longURL := strings.Replace(net, `"url":"https://a.example/api/orders"`, `"url":"https://a.example/`+strings.Repeat("seg/", 60)+`x"`, 1)
	if _, err := ValidateRecord([]byte(longURL)); err != nil {
		t.Fatalf("300-char URL must pass: %v", err)
	}
	userinfo := strings.Replace(net, `"url":"https://a.example/api/orders"`, `"url":"https://u:p@a.example/x"`, 1)
	if _, err := ValidateRecord([]byte(userinfo)); err == nil {
		t.Fatal("userinfo in host accepted")
	}
	huge := strings.Replace(net, `"url":"https://a.example/api/orders"`, `"url":"https://a.example/`+strings.Repeat("x", 3000)+`"`, 1)
	if _, err := ValidateRecord([]byte(huge)); err == nil {
		t.Fatal("3 KiB URL accepted")
	}
}

func TestReducedShapesEnforced(t *testing.T) {
	good := []string{"https://a.example/orders/{id}/items?page=…&sort=…", "https://a.example/", "about:", "blob:", "https://a.example/team/internationalization1/x", "https://a.example/inv/INV-{n}/print"}
	for _, u := range good {
		if !reducedURL(u) {
			t.Errorf("reduced URL rejected: %s", u)
		}
	}
	bad := []string{"https://a.example/x?token=abc123", "https://a.example/x#frag", "https://u:p@a.example/x", "https://a.example/orders/12345", "https://a.example/p/deadbeefdeadbeef", "https://a.example/users/ada%40example.com", "https://a.example/mail/ada@example.com", "https://a.example/x?q=Ada+Lovelace"}
	for _, u := range bad {
		if reducedURL(u) {
			t.Errorf("unreduced URL accepted: %s", u)
		}
	}
	for name, mut := range map[string]func(m map[string]any){
		"text on input": func(m map[string]any) {
			el := m["el"].(map[string]any)
			el["tag"] = "input"
			el["role"] = "textbox"
			el["text"] = "Ada"
		},
		"text on textbox": func(m map[string]any) { el := m["el"].(map[string]any); el["role"] = "textbox"; el["text"] = "Ada" },
		"text on type":    func(m map[string]any) { m["action"] = "type"; m["value_len"] = 3 },
		"unreduced id":    func(m map[string]any) { m["el"].(map[string]any)["id"] = "user-12345" },
		"unreduced hook": func(m map[string]any) {
			m["el"].(map[string]any)["hooks"] = map[string]any{"data-testid": "row-ada@example.com"}
		},
		"query value": func(m map[string]any) { m["page"].(map[string]any)["url"] = "https://a.example/x?token=abc" },
	} {
		if _, err := ValidateRecord(dom(mut)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := ValidateRecord(dom(func(m map[string]any) { m["el"].(map[string]any)["id"] = "user-{n}" })); err != nil {
		t.Errorf("reduced id rejected: %v", err)
	}
}
