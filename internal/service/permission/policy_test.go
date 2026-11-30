package permission

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
	"audio-ui/internal/infra/paths"
)

func TestPolicyTiers(t *testing.T) {
	root := t.TempDir()
	guard, err := paths.NewGuard(root, filepath.Join(root, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	policy := &Policy{Paths: guard}
	cases := []struct {
		tool string
		in   map[string]any
		want port.PolicyDecision
	}{
		{"Write", map[string]any{"file_path": "notes.md"}, port.PolicyConfirm},
		{"Edit", map[string]any{"file_path": "notes.md"}, port.PolicyConfirm},
		{"Read", map[string]any{"file_path": "notes.md"}, port.PolicyAllow},
		{"Bash", map[string]any{"command": "ls -la"}, port.PolicyAllow},
		{"Bash", map[string]any{"command": "git status"}, port.PolicyAllow},
		{"Bash", map[string]any{"command": "python script.py"}, port.PolicyConfirm},
		{"Bash", map[string]any{"command": "rm -rf C:\\"}, port.PolicyDeny},
		{"Bash", map[string]any{"command": "cat ../secret"}, port.PolicyDeny},
		{"Bash", map[string]any{"command": "cat ~/.ssh/id_rsa"}, port.PolicyDeny},
		{"Bash", map[string]any{"command": "cat C:/Users/asus/.ssh/id_rsa"}, port.PolicyDeny},
		{"Bash", map[string]any{"command": "cat runtime/secret"}, port.PolicyDeny},
		{"Bash", map[string]any{"command": "tools/ffmpeg/ffmpeg.exe -version"}, port.PolicyDeny},
		{"Bash", map[string]any{"command": "cat data/secrets.dpapi"}, port.PolicyDeny},
		{"Bash", map[string]any{"command": "cat secrets.dpapi"}, port.PolicyDeny},
		{"Bash", map[string]any{"command": "find . -fprintf C:/Users/asus/out.txt %p"}, port.PolicyDeny},
		{"Bash", map[string]any{"command": "find . -fprintf out.txt %p"}, port.PolicyConfirm},
		{"Bash", map[string]any{"command": "git branch -D important"}, port.PolicyConfirm},
		{"Bash", map[string]any{"command": "git diff --output=C:/Users/asus/out.diff"}, port.PolicyDeny},
		{"mcp__audioui__grep", map[string]any{"pattern": "x", "path": "."}, port.PolicyAllow},
		{"mcp__audioui__read_file", map[string]any{"path": "notes.md"}, port.PolicyAllow},
		{"mcp__audioui__ask_user", map[string]any{}, port.PolicyAllow},
		{"mcp__audioui__get_chain", map[string]any{}, port.PolicyAllow},
		{"mcp__audioui__get_graph", map[string]any{}, port.PolicyAllow},
		{"mcp__audioui__get_node", map[string]any{"nodeId": "n_target"}, port.PolicyAllow},
		{"mcp__audioui__list_node_types", map[string]any{}, port.PolicyAllow},
		{"mcp__audioui__validate", map[string]any{"kind": "script"}, port.PolicyAllow},
		{"mcp__audioui__read_artifact", map[string]any{"artifactId": "sha256:..."}, port.PolicyAllow},
		{"Unknown", map[string]any{}, port.PolicyConfirm},
	}
	for _, item := range cases {
		got := policy.Check(context.Background(), item.tool, item.in)
		if got.Decision != item.want {
			t.Fatalf("%s %v: got %s (%s), want %s", item.tool, item.in, got.Decision, got.Reason, item.want)
		}
	}
}

func TestPolicyRejectsWriteEscape(t *testing.T) {
	root := t.TempDir()
	guard, err := paths.NewGuard(root, filepath.Join(root, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	got := (&Policy{Paths: guard}).Check(context.Background(), "Write", map[string]any{"file_path": "../escape.md"})
	if got.Decision != port.PolicyDeny || got.Tier != valueobject.PermissionHardDeny {
		t.Fatalf("got %+v", got)
	}
}

func TestPolicyEnforcesRunScopedBuiltinFileTools(t *testing.T) {
	root := t.TempDir()
	tree := filepath.Join(root, "trees", "n_root")
	if err := os.MkdirAll(filepath.Join(tree, "steps", "n_current"), 0o755); err != nil {
		t.Fatal(err)
	}
	runtimeDir := filepath.Join(root, "runtime")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runtimeFile := filepath.Join(runtimeDir, "font.txt")
	if err := os.WriteFile(runtimeFile, []byte("font"), 0o600); err != nil {
		t.Fatal(err)
	}
	guard, err := paths.NewRunGuard(tree, "n_current", []string{"n_root", "n_parent", "n_current"}, runtimeDir)
	if err != nil {
		t.Fatal(err)
	}
	runtimeRelative, err := filepath.Rel(tree, runtimeFile)
	if err != nil {
		t.Fatal(err)
	}
	policy := &Policy{Paths: guard}
	cases := []struct {
		name string
		tool string
		args map[string]any
		want port.PolicyDecision
	}{
		{name: "read current ancestor", tool: "Read", args: map[string]any{"file_path": "steps/n_parent/notes.md"}, want: port.PolicyAllow},
		{name: "read current step", tool: "Read", args: map[string]any{"file_path": "steps/n_current/notes.md"}, want: port.PolicyAllow},
		{name: "read sibling", tool: "Read", args: map[string]any{"file_path": "steps/n_sibling/secret.md"}, want: port.PolicyDeny},
		{name: "read shared runtime", tool: "Read", args: map[string]any{"file_path": runtimeFile}, want: port.PolicyAllow},
		{name: "write current step", tool: "Write", args: map[string]any{"file_path": "steps/n_current/out.md"}, want: port.PolicyConfirm},
		{name: "write ancestor", tool: "Edit", args: map[string]any{"file_path": "steps/n_parent/out.md"}, want: port.PolicyDeny},
		{name: "write sibling", tool: "Write", args: map[string]any{"file_path": "steps/n_sibling/out.md"}, want: port.PolicyDeny},
		{name: "write shared runtime", tool: "Write", args: map[string]any{"file_path": runtimeFile}, want: port.PolicyDeny},
		{name: "default glob path", tool: "Glob", args: map[string]any{"pattern": "**/*.md"}, want: port.PolicyDeny},
		{name: "explicit glob path", tool: "Glob", args: map[string]any{"pattern": "**/*.md", "path": "steps/n_parent"}, want: port.PolicyAllow},
		{name: "runtime relative path", tool: "Grep", args: map[string]any{"pattern": "font", "path": runtimeRelative}, want: port.PolicyAllow},
		{name: "logical overlay MCP read", tool: "mcp__audioui__read_file", args: map[string]any{"path": "runtime-fonts/font.txt"}, want: port.PolicyAllow},
		{name: "unknown MCP read tool", tool: "mcp__audioui__read", args: map[string]any{"path": "secret.md"}, want: port.PolicyConfirm},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := policy.Check(context.Background(), tc.tool, tc.args)
			if got.Decision != tc.want {
				t.Fatalf("Check(%s, %v) = %+v, want %s", tc.tool, tc.args, got, tc.want)
			}
			if (tc.want == port.PolicyDeny) != (got.Tier == valueobject.PermissionHardDeny) {
				t.Fatalf("Check(%s) tier = %s, decision = %s", tc.tool, got.Tier, got.Decision)
			}
		})
	}
}

func TestPolicyBashQuoteWildcardAndFlagBypass(t *testing.T) {
	root := t.TempDir()
	guard, err := paths.NewGuard(root, filepath.Join(root, "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	policy := &Policy{Paths: guard}
	cases := []struct {
		name    string
		command string
		want    port.PolicyDecision
		tier    valueobject.PermissionTier
	}{
		// 引号包裹受保护路径或绝对路径 -> 直接 Deny (HardDeny)
		{name: "single quoted secrets", command: "cat 'secrets.dpapi'", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "double quoted secrets", command: `cat "secrets.dpapi"`, want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "double quoted tools", command: `cat "tools/ffmpeg/ffmpeg.exe"`, want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "single quoted tools", command: "cat 'tools/ffmpeg/ffmpeg.exe'", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "quoted posix drive path", command: `cat "/c/Users/asus/.ssh/id_rsa"`, want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "single quoted posix drive path", command: "cat '/c/Users/asus/.ssh/id_rsa'", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "quoted root backslash path", command: `cat "\Windows\win.ini"`, want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},

		// NTFS 末尾点/空格与 ADS 绕过 -> 直接 Deny (HardDeny)
		{name: "trailing dot tools", command: "cat tools.", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "trailing dot secrets", command: "cat secrets.dpapi.", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "ads secrets", command: "cat secrets::$DATA", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "ads secrets dpapi", command: "cat secrets.dpapi::$DATA", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "ads normal file", command: "cat notes.md::$DATA", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "trailing dot normal file", command: "cat notes.md.", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},

		// = 选项粘连绕过 -> 直接 Deny (HardDeny)
		{name: "grep -f=secrets.dpapi", command: "grep -f=secrets.dpapi foo", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "rg --pre=tools/a", command: "rg --pre=tools/a", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "grep --file=secrets.dpapi.", command: "grep --file=secrets.dpapi. foo", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "grep --file=../escape", command: "grep --file=../escape foo", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "grep --file=notes.md::$DATA", command: "grep --file=notes.md::$DATA foo", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},

		// 无 = 但含路径分隔符的选项 -> 越界 Deny 或 Confirm，绝不直通 Allow
		{name: "flag -I../escape", command: "grep -I../escape foo", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "flag -f/etc/passwd", command: "grep -f/etc/passwd foo", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
		{name: "flag -Isteps/n_current/inc", command: "grep -Isteps/n_current/inc foo", want: port.PolicyConfirm, tier: valueobject.PermissionConfirm},
		{name: "long flag with slash", command: "rg --custom/path foo", want: port.PolicyConfirm, tier: valueobject.PermissionConfirm},

		// 安全路径上的引号与通配符 -> 进入 Confirm 而非 Allow
		{name: "quoted safe file", command: `cat "notes.md"`, want: port.PolicyConfirm, tier: valueobject.PermissionConfirm},
		{name: "single quoted safe file", command: "cat 'notes.md'", want: port.PolicyConfirm, tier: valueobject.PermissionConfirm},
		{name: "wildcard star", command: "ls *.md", want: port.PolicyConfirm, tier: valueobject.PermissionConfirm},
		{name: "wildcard question", command: "ls notes?.md", want: port.PolicyConfirm, tier: valueobject.PermissionConfirm},
		{name: "wildcard brackets", command: "grep [a-z] notes.md", want: port.PolicyConfirm, tier: valueobject.PermissionConfirm},

		// 正常只读命令不受影响
		{name: "ls -la", command: "ls -la", want: port.PolicyAllow, tier: valueobject.PermissionAutoAllow},
		{name: "git status", command: "git status", want: port.PolicyAllow, tier: valueobject.PermissionAutoAllow},
		{name: "cat notes.md", command: "cat notes.md", want: port.PolicyAllow, tier: valueobject.PermissionAutoAllow},
		{name: "grep safe --file=notes.md", command: "grep --file=notes.md foo", want: port.PolicyAllow, tier: valueobject.PermissionAutoAllow},
		{name: "find -fprintf local", command: "find . -fprintf out.txt %p", want: port.PolicyConfirm, tier: valueobject.PermissionConfirm},
		{name: "git diff --output absolute", command: "git diff --output=C:/Users/asus/out.diff", want: port.PolicyDeny, tier: valueobject.PermissionHardDeny},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := policy.Check(context.Background(), "Bash", map[string]any{"command": tc.command})
			if got.Decision != tc.want || got.Tier != tc.tier {
				t.Fatalf("Check(Bash, %q) = %+v, want decision=%s tier=%s", tc.command, got, tc.want, tc.tier)
			}
		})
	}
}
