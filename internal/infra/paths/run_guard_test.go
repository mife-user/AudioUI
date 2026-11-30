package paths

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func runGuardFixture(t *testing.T) (string, *RunGuard) {
	t.Helper()
	tree := filepath.Join(t.TempDir(), "trees", "n_root")
	if err := os.MkdirAll(filepath.Join(tree, "steps", "n_current"), 0o755); err != nil {
		t.Fatal(err)
	}
	guard, err := NewRunGuard(tree, "n_current", []string{"n_root", "n_parent", "n_current"})
	if err != nil {
		t.Fatal(err)
	}
	return tree, guard
}

func TestRunGuardReadAndWriteScope(t *testing.T) {
	tree, guard := runGuardFixture(t)

	for _, input := range []string{
		"steps/n_root/root.txt",
		"steps/n_parent/parent.txt",
		"steps/n_current/current.txt",
		filepath.Join(tree, "steps", "n_current", "absolute.txt"),
	} {
		if _, err := guard.ResolveRead(input); err != nil {
			t.Fatalf("ResolveRead(%q) error = %v", input, err)
		}
	}
	for _, input := range []string{".", "steps/n_sibling/secret.txt", "../other-tree/steps/n_current/a.txt"} {
		if _, err := guard.ResolveRead(input); !errors.Is(err, ErrPathDenied) {
			t.Fatalf("ResolveRead(%q) error = %v, want PATH_DENIED", input, err)
		}
	}

	if _, err := guard.ResolveWrite("steps/n_current/output.md"); err != nil {
		t.Fatalf("ResolveWrite(current) error = %v", err)
	}
	for _, input := range []string{"output.md", "steps/n_parent/output.md", "steps/n_sibling/output.md"} {
		if _, err := guard.ResolveWrite(input); !errors.Is(err, ErrPathDenied) {
			t.Fatalf("ResolveWrite(%q) error = %v, want PATH_DENIED", input, err)
		}
	}

	// Bash remains a cooperative tree-wide boundary in M2 (RM-017).
	if _, err := guard.Resolve("steps/n_sibling/readme.md"); err != nil {
		t.Fatalf("Resolve(sibling for Bash boundary) error = %v", err)
	}
}

func TestRunGuardAllowsReadOnlySharedRuntime(t *testing.T) {
	tree, _ := runGuardFixture(t)
	runtimeDir := filepath.Join(t.TempDir(), "runtime")
	file := filepath.Join(runtimeDir, "fonts", "font.txt")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("font"), 0o600); err != nil {
		t.Fatal(err)
	}
	guard, err := NewRunGuard(tree, "n_current", []string{"n_root", "n_parent", "n_current"}, runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(tree, file)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{relative, file} {
		resolved, err := guard.ResolveRead(input)
		if err != nil || filepath.Clean(resolved) != filepath.Clean(file) {
			t.Fatalf("ResolveRead(%q) = %q, %v", input, resolved, err)
		}
	}
	if _, err := guard.ResolveWrite(file); !errors.Is(err, ErrPathDenied) {
		t.Fatalf("ResolveWrite(runtime) error = %v, want PATH_DENIED", err)
	}
	if _, err := guard.ResolveRead(filepath.Join(runtimeDir, "..", "outside.txt")); !errors.Is(err, ErrPathDenied) {
		t.Fatalf("ResolveRead(outside runtime) error = %v, want PATH_DENIED", err)
	}
}

func TestRunGuardRequiresActiveNodeAndValidPath(t *testing.T) {
	tree := t.TempDir()
	cases := []struct {
		name    string
		current string
		path    []string
	}{
		{name: "no active node", path: []string{"n_root"}},
		{name: "empty path", current: "n_current"},
		{name: "wrong tail", current: "n_current", path: []string{"n_root", "n_other"}},
		{name: "duplicate", current: "n_root", path: []string{"n_root", "n_root"}},
		{name: "invalid id", current: "n_current", path: []string{"../escape", "n_current"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewRunGuard(tree, tc.current, tc.path)
			if !errors.Is(err, ErrWorkspaceScopeInvalid) {
				t.Fatalf("NewRunGuard error = %v, want WORKSPACE_SCOPE_INVALID", err)
			}
		})
	}
	if _, err := NewRunGuard(filepath.Join(tree, "missing"), "n_current", []string{"n_root", "n_current"}); !errors.Is(err, ErrWorkspaceScopeInvalid) {
		t.Fatalf("missing tree error = %v", err)
	}
}

func TestRunGuardRejectsJunctionInScopedPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junction test is Windows-only")
	}
	tree, guard := runGuardFixture(t)
	outside := t.TempDir()
	link := filepath.Join(tree, "steps", "n_current", "linked")
	if err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, outside).Run(); err != nil {
		t.Skipf("cannot create junction: %v", err)
	}
	if _, err := guard.ResolveWrite("steps/n_current/linked/output.md"); !errors.Is(err, ErrPathDenied) {
		t.Fatalf("junction write error = %v, want PATH_DENIED", err)
	}
}

func TestRunGuardRejectsToolsAndSecrets(t *testing.T) {
	appRoot := t.TempDir()
	runtimeDir := filepath.Join(appRoot, "runtime")
	toolsFFmpeg := filepath.Join(appRoot, "tools", "ffmpeg", "ffmpeg.exe")
	secretsFile := filepath.Join(appRoot, "data", "secrets.dpapi")
	for _, path := range []string{
		filepath.Join(runtimeDir, "font.txt"),
		toolsFFmpeg,
		secretsFile,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	treeDir := filepath.Join(appRoot, "data", "projects", "p_1", "trees", "n_root")
	stepDir := filepath.Join(treeDir, "steps", "n_current")
	if err := os.MkdirAll(stepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stepDir, "note.md"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	guard, err := NewRunGuard(treeDir, "n_current", []string{"n_root", "n_current"}, runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	rootsGuard, err := NewRunGuardWithRoots(treeDir, "n_current", []string{stepDir}, stepDir, runtimeDir)
	if err != nil {
		t.Fatal(err)
	}

	deniedInputs := []string{
		toolsFFmpeg,
		secretsFile,
		"../../../../tools/ffmpeg/ffmpeg.exe",
		"../../../secrets.dpapi",
		"steps/n_current/tools/ffmpeg.exe",
		"steps/n_current/secrets.dpapi",
		"steps/n_current/secrets",
		"tools.",
		"tools./ffmpeg.exe",
		"secrets.dpapi.",
		"secrets::$DATA",
		"secrets.dpapi::$DATA",
		"steps/n_current/tools.",
		"steps/n_current/secrets.dpapi.",
		"steps/n_current/secrets::$DATA",
		"steps/n_current/secrets.dpapi::$DATA",
		"'secrets.dpapi'",
		`"secrets.dpapi"`,
		filepath.Join(appRoot, "data", "secrets.dpapi."),
		filepath.Join(appRoot, "data", "secrets.dpapi::$DATA"),
		filepath.Join(stepDir, "note.md."),
		filepath.Join(stepDir, "note.md::$DATA"),
		filepath.Join(runtimeDir, "font.txt."),
		filepath.Join(runtimeDir, "font.txt::$DATA"),
	}
	for _, g := range []*RunGuard{guard, rootsGuard} {
		for _, input := range deniedInputs {
			if _, err := g.Resolve(input); !errors.Is(err, ErrPathDenied) {
				t.Fatalf("Resolve(%q) = %v, want PATH_DENIED", input, err)
			}
			if _, err := g.ResolveRead(input); !errors.Is(err, ErrPathDenied) {
				t.Fatalf("ResolveRead(%q) = %v, want PATH_DENIED", input, err)
			}
			if _, err := g.ResolveWrite(input); !errors.Is(err, ErrPathDenied) {
				t.Fatalf("ResolveWrite(%q) = %v, want PATH_DENIED", input, err)
			}
		}
		if _, err := g.ResolveRead("steps/n_current/note.md"); err != nil {
			t.Fatalf("valid ResolveRead failed: %v", err)
		}
		if _, err := g.ResolveRead(filepath.Join(runtimeDir, "font.txt")); err != nil {
			t.Fatalf("valid runtime ResolveRead failed: %v", err)
		}
	}
}
