package api

import (
	"encoding/json"
	"testing"
)

// Two instances of one app type, the second a newer Arr that knows one more
// language and one more implementation (the Sonarr v4 / v5 shape).
const schemaOld = `[
 {"implementation":"LanguageSpecification","implementationName":"Language","extra":"kept",
  "fields":[{"name":"value","type":"select","selectOptions":[
    {"value":1,"name":"English"},{"value":2,"name":"French"}]},
   {"name":"exceptLanguage","type":"checkbox"}]},
 {"implementation":"ReleaseTitleSpecification","fields":[{"name":"value","type":"textbox"}]}
]`

const schemaNew = `[
 {"implementation":"LanguageSpecification","implementationName":"Language",
  "fields":[{"name":"value","type":"select","selectOptions":[
    {"value":1,"name":"English"},{"value":2,"name":"French"},{"value":47,"name":"Azerbaijani"}]},
   {"name":"exceptLanguage","type":"checkbox"}]},
 {"implementation":"ReleaseTitleSpecification","fields":[{"name":"value","type":"textbox"}]},
 {"implementation":"BrandNewSpecification","fields":[{"name":"value","type":"select","selectOptions":[{"value":0,"name":"A"}]}]}
]`

type schemaOpt struct {
	Value       int      `json:"value"`
	Name        string   `json:"name"`
	AvailableOn []string `json:"availableOn"`
}
type schemaField struct {
	Name          string      `json:"name"`
	SelectOptions []schemaOpt `json:"selectOptions"`
}
type schemaImpl struct {
	Implementation string        `json:"implementation"`
	Extra          string        `json:"extra"`
	AvailableOn    []string      `json:"availableOn"`
	Fields         []schemaField `json:"fields"`
}

func decodeSchema(t *testing.T, b []byte) []schemaImpl {
	t.Helper()
	var out []schemaImpl
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out
}

func TestMergeCFSchemas_SingleInstanceUnchanged(t *testing.T) {
	got, err := mergeCFSchemas([]namedCFSchema{{instance: "Sonarr", data: []byte(schemaOld)}})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != schemaOld {
		t.Fatal("a single schema must be returned byte for byte")
	}
}

func TestMergeCFSchemas_UnionAndAvailableOn(t *testing.T) {
	got, err := mergeCFSchemas([]namedCFSchema{
		{instance: "Sonarr v4", data: []byte(schemaOld)},
		{instance: "Sonarr v5", data: []byte(schemaNew)},
	})
	if err != nil {
		t.Fatal(err)
	}
	impls := decodeSchema(t, got)
	if len(impls) != 3 {
		t.Fatalf("want 3 implementations, got %d", len(impls))
	}
	if impls[0].Implementation != "LanguageSpecification" || impls[2].Implementation != "BrandNewSpecification" {
		t.Fatalf("order of first appearance not kept: %+v", impls)
	}
	lang := impls[0]
	if lang.Extra != "kept" {
		t.Error("keys Arr sends must survive the merge")
	}
	if lang.AvailableOn != nil {
		t.Error("an implementation on every instance must not carry availableOn")
	}
	if len(lang.Fields) != 2 {
		t.Fatalf("fields duplicated or lost: %d", len(lang.Fields))
	}
	opts := lang.Fields[0].SelectOptions
	if len(opts) != 3 {
		t.Fatalf("want 3 language options, got %d", len(opts))
	}
	for _, o := range opts[:2] {
		if o.AvailableOn != nil {
			t.Errorf("%s is on both instances and must not be flagged", o.Name)
		}
	}
	if opts[2].Value != 47 || len(opts[2].AvailableOn) != 1 || opts[2].AvailableOn[0] != "Sonarr v5" {
		t.Errorf("Azerbaijani must be flagged as v5 only: %+v", opts[2])
	}
	brand := impls[2]
	if len(brand.AvailableOn) != 1 || brand.AvailableOn[0] != "Sonarr v5" {
		t.Errorf("v5-only implementation must be flagged: %+v", brand.AvailableOn)
	}
	// Its options exist on every instance that has the implementation,
	// so they are not flagged a second time.
	if brand.Fields[0].SelectOptions[0].AvailableOn != nil {
		t.Error("options of a flagged implementation must not repeat the flag")
	}
}

func TestMergeCFSchemas_BadJSON(t *testing.T) {
	_, err := mergeCFSchemas([]namedCFSchema{
		{instance: "A", data: []byte(schemaOld)},
		{instance: "B", data: []byte("not json")},
	})
	if err == nil {
		t.Fatal("want an error for an unreadable schema")
	}
}
