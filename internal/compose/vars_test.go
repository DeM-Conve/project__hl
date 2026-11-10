package compose

import (
	"sort"
	"strings"
	"testing"
)

func TestVariables(t *testing.T) {
	model := `{"services":{"web":{
		"image":"nginx:${TAG:-latest}",
		"command":["--base", "$BASE_PATH/x", "${REQ?missing}", "${ALT+set}", "$$LITERAL", "$$$AFTER_LITERAL", "${1BAD}"],
		"environment":["PASSED", "SET=${FROM_SET}", "LIT=$$NOPE"],
		"build":{"args":{"ARG_PASSED":null,"ARG_SET":"x"}},
		"labels":{"k":"${IN_LABEL}"}}}}`
	got, err := Variables([]byte(model))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for k := range got {
		names = append(names, k)
	}
	sort.Strings(names)
	want := "AFTER_LITERAL ALT ARG_PASSED BASE_PATH FROM_SET IN_LABEL PASSED REQ TAG"
	if s := strings.Join(names, " "); s != want {
		t.Errorf("Variables = %s\nwant        %s", s, want)
	}
}
