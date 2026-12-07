package main

import (
	"strings"
	"testing"
)

func upper(js string) (string, error) { return strings.ToUpper(js), nil }

func TestRewrite(t *testing.T) {
	page := `<!DOCTYPE html><html><head><title>t</title></head><body><script type="text/javascript">a?.b</script></body></html>`
	got, err := rewrite(page, "<!--H-->", upper)
	if err != nil {
		t.Fatal(err)
	}
	want := `<!DOCTYPE html><html><head><!--H--><title>t</title></head><body><script type="text/javascript">A?.B</script></body></html>`
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestRewriteErrors(t *testing.T) {
	ok := `<head></head><script type="text/javascript">x</script>`
	tests := []struct {
		name, page string
		transform  func(string) (string, error)
		wantErr    string
	}{
		{"no head", `<script type="text/javascript">x</script>`, upper, "exactly one <head>"},
		{"two heads", `<head><head>` + ok[6:], upper, "exactly one <head>"},
		{"no script", `<head></head>`, upper, "exactly one <script"},
		{"two scripts", ok + `<script type="text/javascript">y</script>`, upper, "exactly one <script"},
		{"unclosed", `<head></head><script type="text/javascript">x`, upper, "not closed"},
		{"script before head", `<script type="text/javascript">x</script><head>`, upper, "before <head>"},
		{"already rewritten", strings.Replace(ok, ">x<", ">'/__kindle/'<", 1), upper, "already rewritten"},
		{"closing tag in output", ok, func(string) (string, error) { return "'</SCRIPT>'", nil }, "</script"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := rewrite(tt.page, "", tt.transform)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestHeadScriptDiagToggle(t *testing.T) {
	if !strings.Contains(headScript(true), "var diag = /*DIAG*/true;") {
		t.Fatal("diag=true snippet lost its marker")
	}
	off := headScript(false)
	if !strings.Contains(off, "var diag = false;") {
		t.Fatal("diag=false did not disable the reporter")
	}
	if !strings.Contains(off, "window.globalThis = window") {
		t.Fatal("polyfills missing with diag=false")
	}
}
