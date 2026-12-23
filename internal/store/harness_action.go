package store

// ActionSource is where an agent's latest tool call is read in its session file:
// Calls is the path to it, or to a list, in a line whose type is one of Types.
type ActionSource struct {
	TypeField string                `yaml:"type_field" json:"type_field,omitempty"`
	Types     []string              `yaml:"types" json:"types"`
	Calls     string                `yaml:"calls" json:"calls"`
	Name      string                `yaml:"name" json:"name"`
	Input     string                `yaml:"input" json:"input"`
	At        string                `yaml:"at" json:"at"`
	Words     []string              `yaml:"words" json:"words,omitempty"`
	Command   []string              `yaml:"command" json:"command,omitempty"`
	Tools     map[string]ActionTool `yaml:"tools" json:"tools"`
}

// ActionTool is what a call of one tool says. On a text input the first Match
// whose Pattern matches wins, its group "file" or "command" naming what for.
type ActionTool struct {
	Pattern string       `yaml:"pattern" json:"pattern,omitempty"`
	Say     string       `yaml:"say" json:"say,omitempty"`
	File    string       `yaml:"file" json:"file,omitempty"`
	Skip    bool         `yaml:"skip" json:"skip,omitempty"`
	Match   []ActionTool `yaml:"match" json:"match,omitempty"`
}
