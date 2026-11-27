package tool

import "testing"

func TestCoerceArgsToSchema(t *testing.T) {
	params := objParam(map[string]any{
		"id":    intParam("n"),
		"names": map[string]any{"type": "array"},
		"ok":    map[string]any{"type": "boolean"},
		"text":  strParam("s"),
	})
	got := CoerceArgsToSchema(`{"id":"7","names":"[\"a\",\"b\"]","ok":"true","text":"[1]"}`, params)
	want := `{"id":7,"names":["a","b"],"ok":true,"text":"[1]"}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	if in := `{"id":3}`; CoerceArgsToSchema(in, params) != in {
		t.Fatal("valid args must be unchanged")
	}
	if in := `{"names":"not json"}`; CoerceArgsToSchema(in, params) != in {
		t.Fatal("unparseable value must be unchanged")
	}
}
