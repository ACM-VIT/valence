package lang_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/ACM-VIT/valence/pkg/lang"
)

func TestDefaultRegistry(t *testing.T) {
	registry, err := lang.Default()
	if err != nil {
		t.Fatal(err)
	}
	if got := registry.IDs(); !slices.Equal(got, []string{"c17", "cpp17", "python3"}) {
		t.Fatalf("IDs = %v, want c17, cpp17 and python3", got)
	}
	c, ok := registry.Get("c17")
	if !ok || c.Source != "main.c" || c.Artifact != "main" ||
		!slices.Equal(c.Compile, []string{"/usr/bin/gcc", "-std=gnu17", "-O2", "-pipe", "-o", "main", "main.c", "-lm"}) ||
		!slices.Equal(c.Run, []string{"./main"}) || c.CompileLimits.MemoryKiB != 524288 ||
		c.RunProcesses != 1 || !strings.Contains(c.Template, "int main(void)") {
		t.Fatalf("unexpected C17 entry: %+v", c)
	}
	cpp, ok := registry.Get("cpp17")
	if !ok || cpp.Source != "main.cpp" || cpp.Artifact != "main" ||
		!slices.Equal(cpp.Compile, []string{"/usr/bin/g++", "-std=gnu++17", "-O2", "-pipe", "-o", "main", "main.cpp"}) ||
		!slices.Equal(cpp.Run, []string{"./main"}) || cpp.CompileLimits.MemoryKiB != 524288 ||
		cpp.CompileLimits.Processes != 16 || !strings.Contains(cpp.Template, "int main()") {
		t.Fatalf("unexpected C++17 entry: %+v", cpp)
	}
	python, ok := registry.Get("python3")
	if !ok || python.Source != "main.py" || len(python.Compile) != 0 || python.Artifact != "" ||
		!slices.Equal(python.Run, []string{"/usr/bin/python3", "main.py"}) ||
		python.RunProcesses != 1 || !strings.Contains(python.Template, "def main():") {
		t.Fatalf("unexpected Python 3 entry: %+v", python)
	}
	if _, ok := registry.Get("unknown"); ok {
		t.Fatal("lookup accepted an unknown language ID")
	}

	cpp.Compile[0], cpp.Run[0] = "changed", "changed"
	cp, _ := registry.Get("cpp17")
	if cp.Compile[0] != "/usr/bin/g++" || cp.Run[0] != "./main" {
		t.Fatalf("lookup exposed mutable registry commands: %+v", cp)
	}
}

func TestParseInvalidRegistry(t *testing.T) {
	const entry = `  - id: python3
    name: Python 3
    source: main.py
    run: [/usr/bin/python3, main.py]
    run_processes: 1
    run_file_size_kib: 65536
    template: pass
`
	const valid = "languages:\n" + entry
	tests := []struct {
		name string
		data string
		want string
	}{
		{"empty list", "languages: []", "at least one language"},
		{"duplicate ID", valid + entry, `duplicate language ID "python3"`},
		{"second document", valid + "---\nlanguages: []", "exactly one YAML document"},
		{"unknown field", valid + "    run_foo: 1\n", "field run_foo not found"},
		{"missing ID", strings.Replace(valid, "id: python3", "id: ''", 1), "id must match"},
		{"nested source", strings.Replace(valid, "source: main.py", "source: ../main.py", 1), "source must be a plain filename"},
		{"blank template", strings.Replace(valid, "template: pass", "template: ''", 1), "template is required"},
		{"missing run", strings.Replace(valid, "    run: [/usr/bin/python3, main.py]\n", "", 1), "run: command must include an executable"},
		{"shell string", strings.Replace(valid, "[/usr/bin/python3, main.py]", "/usr/bin/python3 main.py", 1), "cannot unmarshal"},
		{"blank executable", strings.Replace(valid, "/usr/bin/python3", `" "`, 1), "run: command must include an executable"},
		{"bare name", strings.Replace(valid, "/usr/bin/python3", "python3", 1), "run: executable must be an absolute path"},
		{"outside workspace", strings.Replace(valid, "/usr/bin/python3", "./../main.py", 1), "run: executable must be an absolute path"},
		{"invalid argument", strings.Replace(valid, "main.py]", `"main\0.py"]`, 1), "NUL bytes"},
		{"zero process limit", strings.Replace(valid, "run_processes: 1", "run_processes: 0", 1), "run_processes must be"},
		{"out of range file size limit", strings.Replace(valid, "run_file_size_kib: 65536", "run_file_size_kib: 65537", 1), "run_file_size_kib must be"},
		{"artifact without compile", valid + "    artifact: main\n", "require a compile command"},
		{"empty compile", valid + "    compile: []\n", "compile: command must include an executable"},
		{"missing artifact", valid + "    compile: [/usr/bin/g++]\n", "artifact must be a plain filename"},
		{"missing compile limits", valid + "    compile: [/usr/bin/g++]\n    artifact: main\n", "compile_limits.cpu_time_ms must be"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := lang.Parse([]byte(tt.data))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Parse error = %v, want %q", err, tt.want)
			}
		})
	}
}
