package templates

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

// englishFile holds the English title, description and parameter texts of a
// template, next to its version directories (<name>/en.yaml). It applies to
// every version; a parameter it does not list keeps the Dutch text, which
// the server catalogue may still translate.
const englishFile = "en.yaml"

// English is the English text of a template.
type English struct {
	Title       string                  `yaml:"title"`
	Description string                  `yaml:"description"`
	Params      map[string]EnglishParam `yaml:"params"`
}

// EnglishParam is the English label and help of one parameter.
type EnglishParam struct {
	Label string `yaml:"label"`
	Help  string `yaml:"help"`
}

func readEnglish(fsys fs.FS, name string) (*English, error) {
	b, err := fs.ReadFile(fsys, path.Join(name, englishFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var en English
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&en); err != nil {
		return nil, fmt.Errorf("%s/%s: %w", name, englishFile, err)
	}
	return &en, nil
}

// Text gives the title, description and parameters of the template in lang.
// Only English has its own texts; any other language, or a text the English
// file leaves out, keeps the original.
func (t *Template) Text(lang string) (title, description string, params []Param) {
	title, description, params = t.Title, t.Description, t.Params
	if lang != "en" || t.English == nil {
		return title, description, params
	}
	en := t.English
	if en.Title != "" {
		title = en.Title
	}
	if en.Description != "" {
		description = en.Description
	}
	params = make([]Param, len(t.Params))
	for i, p := range t.Params {
		if e, ok := en.Params[p.Name]; ok {
			if e.Label != "" {
				p.Label = e.Label
			}
			if e.Help != "" {
				p.Help = e.Help
			}
		}
		params[i] = p
	}
	return title, description, params
}
