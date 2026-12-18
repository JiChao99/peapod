package main

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type workflowDefinition struct {
	On struct {
		Push struct {
			Branches []string `yaml:"branches"`
		} `yaml:"push"`
		PullRequest struct {
			Paths []string `yaml:"paths"`
		} `yaml:"pull_request"`
		WorkflowDispatch yaml.Node `yaml:"workflow_dispatch"`
	} `yaml:"on"`
	Permissions map[string]string      `yaml:"permissions"`
	Jobs        map[string]workflowJob `yaml:"jobs"`
}

type workflowJob struct {
	RunsOn      string            `yaml:"runs-on"`
	Permissions map[string]string `yaml:"permissions"`
	Strategy    struct {
		Matrix struct {
			OS      []string                  `yaml:"os"`
			Include []workflowMatrixDimension `yaml:"include"`
		} `yaml:"matrix"`
	} `yaml:"strategy"`
	Steps []workflowStep `yaml:"steps"`
}

type workflowMatrixDimension struct {
	Name string `yaml:"name"`
	OS   string `yaml:"os"`
}

type workflowStep struct {
	Name             string            `yaml:"name"`
	If               string            `yaml:"if"`
	Run              string            `yaml:"run"`
	Uses             string            `yaml:"uses"`
	WorkingDirectory string            `yaml:"working-directory"`
	Env              map[string]string `yaml:"env"`
	With             map[string]any    `yaml:"with"`
}

func TestMacOSWorkflowContract(t *testing.T) {
	ci := readWorkflowForTest(t, "ci.yml")
	if !containsString(ci.Jobs["build"].Strategy.Matrix.OS, "macos-latest") {
		t.Error("ci.yml must test on macos-latest")
	}
	for _, command := range []string{"go build ./...", "go vet ./...", "go test ./..."} {
		if !jobHasRun(ci.Jobs["build"], command) {
			t.Errorf("ci.yml macOS job missing %q", command)
		}
	}

	macos := readWorkflowForTest(t, "build-macos.yml")
	if macos.Jobs["build"].RunsOn != "macos-latest" {
		t.Error("build-macos.yml must run on macos-latest")
	}
	if !containsString(macos.On.Push.Branches, "main") || !containsString(macos.On.PullRequest.Paths, "**/*.go") {
		t.Error("build-macos.yml must validate main and Go-source pull requests")
	}
	if macos.On.WorkflowDispatch.Kind == 0 {
		t.Error("build-macos.yml must support workflow_dispatch")
	}
	for _, command := range []string{
		"go tool mygo build -platform darwin/universal",
		"bash scripts/verify-macos-package.sh build/darwin-universal",
	} {
		if !jobHasRun(macos.Jobs["build"], command) {
			t.Errorf("build-macos.yml missing %q", command)
		}
	}
	collect := findStep(macos.Jobs["build"], "Collect macOS packages")
	if !strings.Contains(collect.Run, `tar -czf "dist/peapod-${version}-macos-universal-app.tar.gz"`) || !strings.Contains(collect.Run, "cp build/darwin-universal/*.dmg dist/") {
		t.Errorf("build-macos.yml must collect an app archive and DMG in dist, got %q", collect.Run)
	}
	upload := findStep(macos.Jobs["build"], "Upload macOS packages")
	if upload.Uses != "actions/upload-artifact@v7" {
		t.Errorf("build-macos.yml upload step uses %q", upload.Uses)
	}
	if uploadPath := stringValue(upload.With["path"]); uploadPath != "dist/*" {
		t.Errorf("build-macos.yml must upload the collected dist directory, got %q", uploadPath)
	}

	release := readWorkflowForTest(t, "release.yml")
	if !strings.Contains(findStep(release.Jobs["build"], "Require MyGo updater signing key").Env["MYGO_UPDATER_PRIVATE_KEY"], "secrets.MYGO_UPDATER_PRIVATE_KEY") ||
		!jobHasRun(release.Jobs["build"], "Set the MYGO_UPDATER_PRIVATE_KEY repository secret") {
		t.Error("release.yml must fail clearly when the updater signing key is missing")
	}
	var macosDimension bool
	for _, dimension := range release.Jobs["build"].Strategy.Matrix.Include {
		if dimension.Name == "macos-universal" && dimension.OS == "macos-latest" {
			macosDimension = true
		}
	}
	if !macosDimension {
		t.Error("release.yml must build macOS Universal on macos-latest")
	}
	for _, stepName := range []string{
		"Build Windows executable and NSIS installer",
		"Build macOS Universal app and DMG",
		"Build Linux amd64 and arm64 packages",
	} {
		step := findStep(release.Jobs["build"], stepName)
		if !strings.Contains(step.Env["MYGO_UPDATER_PRIVATE_KEY"], "secrets.MYGO_UPDATER_PRIVATE_KEY") ||
			step.Env["GH_TOKEN"] != "${{ github.token }}" {
			t.Errorf("%s must receive the updater key and read-only GitHub token only while building", stepName)
		}
	}
	for _, command := range []string{
		"go tool mygo build -platform darwin/universal",
		"bash scripts/verify-macos-package.sh build/darwin-universal --require-updater",
		"cp build/darwin-universal/*.dmg dist/",
		`cp "build/darwin-universal/peapod-${PACKAGE_VERSION}-darwin-universal.tar.gz" dist/`,
		"cp build/darwin-universal/update-darwin-universal.json dist/",
		`cp "build/windows-amd64/peapod-${PACKAGE_VERSION}-windows-amd64.tar.gz" dist/`,
		"cp build/windows-amd64/update-windows-amd64.json dist/",
		"cp build/linux-amd64/update-linux-amd64.json dist/",
		"cp build/linux-arm64/update-linux-arm64.json dist/",
	} {
		if !jobHasRun(release.Jobs["build"], command) {
			t.Errorf("release.yml missing %q", command)
		}
	}
	if !jobHasRun(release.Jobs["release"], "sha256sum --binary -- * > SHA256SUMS") {
		t.Error("release.yml must generate SHA256SUMS")
	}
}

func TestReleaseVerificationContract(t *testing.T) {
	release := readWorkflowForTest(t, "release.yml")
	if len(release.Permissions) != 1 || release.Permissions["contents"] != "read" {
		t.Errorf("release.yml top-level permissions = %v, want only contents: read", release.Permissions)
	}
	if perms := release.Jobs["build"].Permissions; len(perms) != 0 {
		t.Errorf("release.yml build job must not request job-level permissions, got %v", perms)
	}
	job := release.Jobs["release"]
	for scope, want := range map[string]string{
		"contents":     "write",
		"id-token":     "write",
		"attestations": "write",
	} {
		if got := job.Permissions[scope]; got != want {
			t.Errorf("release job permission %s = %q, want %q", scope, got, want)
		}
	}
	if len(job.Permissions) != 3 {
		t.Errorf("release job permissions = %v, want only contents, id-token, attestations", job.Permissions)
	}

	steps := job.Steps
	findStep := func(match func(workflowStep) bool) int {
		for i, step := range steps {
			if match(step) {
				return i
			}
		}
		return -1
	}
	checks := []struct {
		name  string
		index int
	}{
		{"SHA256SUMS generation", findStep(func(step workflowStep) bool {
			return strings.Contains(step.Run, "sha256sum --binary -- * > SHA256SUMS")
		})},
		{"cosign installer", findStep(func(step workflowStep) bool {
			return strings.HasPrefix(step.Uses, "sigstore/cosign-installer@v")
		})},
		{"cosign sign-blob", findStep(func(step workflowStep) bool {
			return strings.Contains(step.Run, "cosign sign-blob") &&
				strings.Contains(step.Run, "--bundle SHA256SUMS.sigstore.json") &&
				strings.HasSuffix(strings.TrimSpace(step.Run), " SHA256SUMS") &&
				step.WorkingDirectory == "dist"
		})},
		{"artifact attestation", findStep(func(step workflowStep) bool {
			return strings.HasPrefix(step.Uses, "actions/attest-build-provenance@v") &&
				stringValue(step.With["subject-path"]) == "dist/*"
		})},
		{"GitHub Release publish", findStep(func(step workflowStep) bool {
			return strings.Contains(step.Run, "gh release create")
		})},
	}
	for _, check := range checks {
		if check.index < 0 {
			t.Fatalf("release.yml release job is missing the %s step", check.name)
		}
	}
	for i := 1; i < len(checks); i++ {
		if checks[i-1].index >= checks[i].index {
			t.Errorf("release.yml step %q (index %d) must come before %q (index %d)",
				checks[i-1].name, checks[i-1].index, checks[i].name, checks[i].index)
		}
	}
}

func readWorkflowForTest(t *testing.T, name string) workflowDefinition {
	t.Helper()
	data, err := os.ReadFile(".github/workflows/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var workflow workflowDefinition
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	return workflow
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func jobHasRun(job workflowJob, want string) bool {
	for _, step := range job.Steps {
		if strings.Contains(step.Run, want) {
			return true
		}
	}
	return false
}

func findStep(job workflowJob, name string) workflowStep {
	for _, step := range job.Steps {
		if step.Name == name {
			return step
		}
	}
	return workflowStep{}
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}
