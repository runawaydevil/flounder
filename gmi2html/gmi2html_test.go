package gmi2html

import (
	"bytes"
	"html"
	"strings"
	"testing"
)

type test struct {
	name     string
	in       string
	expected string
}

var tests = []test{
	{"plain text", "foo\n", "<p>foo</p>\n"},
	{"html safe", "<\n", "<p>&lt;</p>\n"},
	{"new lines", "foo\n\nbar", "<p>foo</p>\n<br />\n<p>bar</p>\n"},
	{"headers", "#h1\n##h2\n###h3\n####h4>", `<h1>h1</h1>
<h2>h2</h2>
<h3>h3</h3>
<h3>#h4&gt;</h3>
`},
	{"link unnamed", "=> https://google.com", "<p><a href='\"https://google.com\"'>https://google.com</a></p>\n"},
	{"named link", "=> http://google.com/img.png goo'gle", "<p><a href='\"http://google.com/img.png\"'>goo&#39;gle</a></p>\n"},
	{"unsafe link", "=> javascript:alert(1);", "<p>javascript:alert(1);</p>\n"},
	{"blockquote", "hi\n>hello\n>world\n>>#alex\n", `<p>hi</p>
<blockquote>
<p>hello</p>
<p>world</p>
<p>&gt;#alex</p>
</blockquote>
`},
	{"list", "* 1\n* 2>", `<ul>
<li>1</li>
<li>2&gt;</li>
</ul>
`},
	{"pre", "```\n#hi\n```", "<pre>\n#hi\n</pre>\n"},
	{"pre-alt", "```alt\n#hi\n```", "<pre title='alt'>\n#hi\n</pre>\n"},
	{"image link default", "=> https://example.com/photo.jpg A photo", "<p><a href='\"https://example.com/photo.jpg\"'>A photo</a></p>\n"},
	{"image link unnamed default", "=> https://example.com/photo.png", "<p><a href='\"https://example.com/photo.png\"'>https://example.com/photo.png</a></p>\n"},
}

// defaults
func TestConvertHTML(t *testing.T) {
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out = ConvertString(tc.in)
			if out != tc.expected {
				t.Errorf("mismatch:\n%s\n\n%s", out, tc.expected)
			}
		})
	}
}

func TestConfiguration(t *testing.T) {
	bqTest := []test{
		{"deep-nesting", ">>>hi\n>#hello\n>bye\nha", `<blockquote>
<blockquote>
<blockquote>
<p>hi</p>
</blockquote>
</blockquote>
<h1>hello</h1>
<p>bye</p>
</blockquote>
<p>ha</p>
`},
		{"plain text", "foo\n", "<p>bar</p>\n"},
		{"image link inline", "=> https://example.com/photo.jpg A photo", "<p><img src='\"https://example.com/photo.jpg\"' alt='\"A photo\"' title='\"A photo\"' /></p>\n"},
	}
	for _, tc := range append(bqTest) {
		t.Run(tc.name, func(t *testing.T) {
			r := strings.NewReader(tc.in)
			var b bytes.Buffer
			g := NewReader(r)
			g.NestedBlocks = true
			g.InlineImages = true
			g.FilterText = func(s string) string { return html.EscapeString(strings.Replace(s, "foo", "bar", 1)) }
			_ = g.WriteHTML(&b)
			out := b.String()
			if out != tc.expected {
				t.Errorf("mismatch:\n%s\n\n%s", out, tc.expected)
			}
		})
	}
}
