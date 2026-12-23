package main

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed docs/SKILL.md
var peapodSkill []byte

const cliHelp = `Peapod - repeat less, know more.

Usage:
  Peapod                 Open the Peapod window.
  Peapod mcp             Run the stdio MCP bridge for AI agents.
  Peapod skill           Print Peapod's agent skill (SKILL.md).
  Peapod skill --install Install the skill into ~/.claude/skills and ~/.agents/skills.
  Peapod --version       Print the version.
`

// runCLI handles the non-GUI commands. The boolean reports whether a command
// was handled; when false, main continues to the normal window startup.
func runCLI(args []string, stdin io.Reader, stdout, stderr io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "mcp":
		if err := runMCPShim(context.Background(), stdin, stdout, stderr); err != nil {
			fmt.Fprintf(stderr, "peapod mcp: %v\n", err)
			return 1, true
		}
		return 0, true
	case "skill":
		return runSkillCLI(args[1:], stdout, stderr), true
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, appVersion)
		return 0, true
	case "help", "--help", "-h":
		fmt.Fprint(stdout, cliHelp)
		return 0, true
	}
	return 0, false
}

func runSkillCLI(args []string, stdout, stderr io.Writer) int {
	install := false
	for _, arg := range args {
		switch arg {
		case "--install", "install":
			install = true
		default:
			fmt.Fprintf(stderr, "peapod skill: unknown argument %q\n", arg)
			return 2
		}
	}
	if !install {
		if _, err := stdout.Write(peapodSkill); err != nil {
			fmt.Fprintf(stderr, "peapod skill: write output: %v\n", err)
			return 1
		}
		return 0
	}
	dirs, err := skillInstallDirs()
	if err != nil {
		fmt.Fprintf(stderr, "peapod skill --install: %v\n", err)
		return 1
	}
	installed, skipped, err := installPeapodSkill(dirs)
	if err != nil {
		fmt.Fprintf(stderr, "peapod skill --install: %v\n", err)
		return 1
	}
	for _, path := range installed {
		fmt.Fprintf(stdout, "installed %s\n", path)
	}
	for _, path := range skipped {
		fmt.Fprintf(stderr, "kept existing non-Peapod skill at %s\n", path)
	}
	return 0
}

func skillInstallDirs() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return []string{
		filepath.Join(home, ".claude", "skills", "peapod"),
		filepath.Join(home, ".agents", "skills", "peapod"),
	}, nil
}

// installPeapodSkill writes SKILL.md into each directory. It only overwrites
// an existing file when its front matter names this skill as peapod (or when
// it is already identical), so a different user-authored skill is preserved.
func installPeapodSkill(dirs []string) (installed, skipped []string, err error) {
	for _, dir := range dirs {
		path := filepath.Join(dir, "SKILL.md")
		if existing, rerr := os.ReadFile(path); rerr == nil {
			if !skillIsPeapod(existing) {
				skipped = append(skipped, path)
				continue
			}
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return installed, skipped, err
		}
		if err := os.WriteFile(path, peapodSkill, 0o644); err != nil {
			return installed, skipped, err
		}
		installed = append(installed, path)
	}
	return installed, skipped, nil
}

// skillIsPeapod parses the YAML front matter and checks its name field, so
// quoted values and comments work and description text cannot false-positive.
func skillIsPeapod(data []byte) bool {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return false
	}
	rest := strings.TrimPrefix(text, "---\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return false
	}
	var meta struct {
		Name string `yaml:"name"`
	}
	if err := yaml.Unmarshal([]byte(rest[:end]), &meta); err != nil {
		return false
	}
	return strings.TrimSpace(meta.Name) == "peapod"
}
