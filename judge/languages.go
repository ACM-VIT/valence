package judge

import _ "embed"

//go:embed languages.yaml
var languagesYAML string

func LanguagesYAML() string { return languagesYAML }
