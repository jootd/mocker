package router

import (
	"net/http"
	"net/url"
	"regexp"
	"testing"
)

func TestTemplate(t *testing.T) {
	const js, txt, htm = "application/json", "text/plain", "text/html"
	f := func() *facts {
		return &facts{
			method: "POST", host: "h",
			query:  url.Values{"q": {`a"b<i>`}, "n": {"007"}, "ok": {"true"}},
			header: http.Header{"X-Id": {"abc"}},
			params: map[string]string{"id": "42", "slug": "x-1"},
			body:   []byte(`{"user":{"email":"a@b.c","age":9007199254740993},"items":[{"sku":"s"}],"none":null}`),
		}
	}
	tests := []struct{ name, ct, in, want string }{
		{"number from path", js, `{"id":{{path.id}}}`, `{"id":42}`},
		{"text from path is quoted", js, `{"id":{{path.slug}}}`, `{"id":"x-1"}`},
		{"kept as string inside quotes", js, `{"id":"{{path.id}}"}`, `{"id":"42"}`},
		{"escaped inside a string", js, `{"q":"<{{query.q}}>"}`, `{"q":"<a\"b<i>>"}`},
		{"escaped quote before placeholder", js, `{"q":"\"{{path.id}}"}`, `{"q":"\"42"}`},
		{"leading zeros are not a number", js, `[{{query.n}},{{query.ok}}]`, `["007",true]`},
		{"body values keep their type", js, `[{{body.user.email}},{{body.user.age}},{{body.items}},{{body.none}}]`, `["a@b.c",9007199254740993,[{"sku":"s"}],null]`},
		{"array index", js, `"{{ body.items.0.sku }}"`, `"s"`},
		{"missing", js, `[{{query.x}},"{{query.x}}",{{body.items.9.sku}}]`, `[null,"",null]`},
		{"fallback", js, `[{{query.page|1}},"{{query.page | one}}",{{query.ok|no}}]`, `[1,"one",true]`},
		{"header and method", txt, `{{header.x-id}} {{method}} {{query.q}}`, `abc POST a"b<i>`},
		{"html is escaped", htm, `<b>{{query.q}}</b>`, `<b>a&#34;b&lt;i&gt;</b>`},
		{"closing braces after a placeholder", js, `{"a":{"b":{{path.id}}}}`, `{"a":{"b":42}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := ParseTemplate(tt.in, tt.ct)
			if err != nil {
				t.Fatal(err)
			}
			if got := tpl.render(f()); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}

	form := &facts{header: http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, body: []byte("email=a%40b.c&n=5")}
	tpl, _ := ParseTemplate(`[{{body.email}},{{body.n}}]`, js)
	if got := tpl.render(form); got != `["a@b.c",5]` {
		t.Errorf("form: %s", got)
	}

	tpl, _ = ParseTemplate(`{{uuid}} {{now}} {{timestamp}} {{randomInt 3 4}}`, txt)
	if got := tpl.render(f()); !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12} \d{4}-\d\d-\d\dT[\d:.]+Z \d{10} [34]$`).MatchString(got) {
		t.Errorf("generated: %s", got)
	}

	for _, bad := range []string{"{{}}", "{{foo}}", "{{path.}}", "{{randomInt 5 1}}", "{{randomInt a b}}", "{{#if x}}"} {
		if _, err := ParseTemplate(bad, txt); err == nil {
			t.Errorf("%s: expected an error", bad)
		}
	}
}
