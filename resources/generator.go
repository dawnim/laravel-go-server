package resources

import (
	"embed"
	"text/template"
)

//go:embed stubs/*.stub
var stubs embed.FS

var Generator = template.Must(template.ParseFS(stubs, "stubs/*.stub"))
