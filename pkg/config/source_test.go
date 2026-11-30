package config

import "testing"

func TestValueSource(t *testing.T) {
	source := ValueSource{Value: Config{Env: "test", GoogleAllowedDomains: []string{"test.invalid"}}}
	value, err := source.Load()
	if err != nil || value.Env != "test" {
		t.Fatalf("Load = %+v, %v", value, err)
	}
	value.GoogleAllowedDomains[0] = "changed.invalid"
	if source.Value.GoogleAllowedDomains[0] != "test.invalid" {
		t.Fatal("caller mutated the configured value")
	}
}
