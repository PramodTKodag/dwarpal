package bashcmd

import (
	"strings"
	"testing"
)

// TestPrefixDoesNotCoverDestructiveSibling checks that the prefix learned from a read-only
// subcommand is neither equal to nor a word prefix of its destructive sibling, so the learned
// "Bash(<prefix> *)" rule never allows the sibling.
func TestPrefixDoesNotCoverDestructiveSibling(t *testing.T) {
	tests := []struct{ readOnly, destructive string }{
		{"git stash list", "git stash clear"},
		{"git stash show", "git stash drop"},
		{"docker system df", "docker system prune -af"},
		{"docker volume ls", "docker volume rm data"},
		{"docker image ls", "docker image prune -a"},
		{"docker network ls", "docker network rm web"},
		{"gh repo view", "gh repo delete acme --yes"},
		{"gh release list", "gh release delete v1"},
		{"gh secret list", "gh secret set TOKEN"},
	}
	for _, tt := range tests {
		t.Run(tt.readOnly, func(t *testing.T) {
			cmds, err := Split(tt.readOnly)
			if err != nil || len(cmds) != 1 {
				t.Fatalf("Split(%q) = %v, %v", tt.readOnly, cmds, err)
			}
			prefix, ok := Prefix(cmds[0])
			if !ok {
				t.Fatalf("Prefix(%q) is not learnable", tt.readOnly)
			}
			if tt.destructive == prefix || strings.HasPrefix(tt.destructive, prefix+" ") {
				t.Errorf("prefix %q covers %q", prefix, tt.destructive)
			}
		})
	}
}

func TestPrefix(t *testing.T) {
	tests := []struct {
		src    string
		want   string
		wantOK bool
	}{
		{"npm run test -- --watch", "npm run test", true},
		{"npm run test:unit", "npm run test:unit", true},
		{"npm run", "", false},
		{"npm install lodash", "npm install", true},
		{"git status --short", "git status", true},
		{"git -C web status", "", false},
		{"go test ./...", "go test", true},
		{"go mod tidy", "go mod tidy", true},
		{"docker compose up -d", "docker compose up", true},
		{"gh pr create --fill", "gh pr create", true},
		{"ls -la", "ls", true},
		{"find . -name x", "", false},
		{"sort -o out.txt in.txt", "", false},
		{"rg --pre ./x foo", "", false},
		{"uniq a b", "", false},
		{"tree -o out.txt", "", false},
		{"date -s 2020-01-01", "", false},
		{"mytool sync --all", "mytool sync", true},
		{"mytool", "", false},
		{"rm", "", false},
		{"git", "", false},
		{"rm build -rf ~", "", false},
		{"ssh prod uptime", "", false},
		{"python3 script.py", "", false},
		{"node app.js", "", false},
		{"npm exec foo", "", false},
		{"pnpm exec foo", "", false},
		{"yarn exec foo", "", false},
		{"bun x foo", "", false},
		{"go run ./cmd/x", "", false},
		{"cargo run --release", "", false},
		{"docker compose exec app sh", "", false},
		{"docker compose run app sh", "", false},
		{"kubectl run x --image=y", "", false},
		{"kubectl debug pod/x", "", false},
		{"git config alias.x '!rm -rf /'", "", false},
		{"gh api /user", "", false},
		{"docker compose", "", false},
		{"uv run", "", false},
		{"poetry run", "", false},
		{"bun run", "", false},
		{"gh pr", "", false},
		{"go mod", "", false},
		{"npm x foo", "", false},
		{"npm explore foo", "", false},
		{"npm init foo", "", false},
		{"npm create foo", "", false},
		{"yarn create foo", "", false},
		{"yarn node x.js", "", false},
		{"pnpm create foo", "", false},
		{"bun exec foo", "", false},
		{"bun create foo", "", false},
		{"uv tool run ruff", "", false},
		{"docker container run alpine", "", false},
		{"docker container exec app sh", "", false},
		{"gh extension install x", "", false},
		{"gh ext list", "", false},
		{"gh alias set a b", "", false},
		{"git submodule foreach x", "", false},
		{"git bisect run x", "", false},
		{"git filter-branch --tree-filter x", "", false},
		{"git difftool", "", false},
		{"git mergetool", "", false},
		{"uv run python x.py", "", false},
		{"poetry run python x.py", "", false},
		{"uv run bash x", "", false},
		{"uv run rm x", "", false},
		{"bundle exec rake", "", false},
		{"pipx run x", "", false},
		{"setsid bash", "", false},
		{"flock f bash", "", false},
		{"strace sh", "", false},
		{"pkexec bash", "", false},
		{"su root", "", false},
		{"watch git status", "", false},
		{"nix run x", "", false},
		{"mise x node", "", false},
		{"dotnet run", "", false},
		{"swift run", "", false},
		{"tar xzf a.tgz", "", false},
		{"sed 1d f", "", false},
		{"zip a f", "", false},
		{"psql mydb", "", false},
		{"kill 1234", "", false},
		{"mytool run x", "", false},
		{"mytool exec x", "", false},
		{"mytool shell", "", false},
		{"mytool python", "", false},
		{"mytool git status", "", false},
		{"mytool npm", "", false},
		{"RM build", "", false},
		{"ENV git status", "", false},
		{"Git status", "", false},
		{"BASH x", "", false},
		{"curl https://example.com", "", false},
		{"./scripts/build.sh", "", false},
		{"rm -rf build", "", false},
		{"CI=1 npm test", "", false},
		{"npx prettier .", "", false},
		{"go test ./... > out.txt", "", false},
		{"echo $(date)", "", false},
		// the program after a runner, and words checked against the lists, fold case
		{"uv run pytest -x", "uv run pytest", true},
		{"uv run PYTHON x.py", "", false},
		{"uv run Python3 x.py", "", false},
		{"uv run BASH x", "", false},
		{"poetry run PYTHON x.py", "", false},
		{"poetry run Pytest", "", false},
		{"mytool PYTHON", "", false},
		{"npm EXEC foo", "", false},
		{"git STASH pop", "", false},
		// destructive subcommand groups: only the listed read-only subcommands are learned
		{"git stash list", "git stash list", true},
		{"git stash show -p", "git stash show", true},
		{"git stash", "", false},
		{"git stash pop", "", false},
		{"git stash clear", "", false},
		{"git stash drop", "", false},
		{"docker system df", "docker system df", true},
		{"docker system", "", false},
		{"docker system prune -af", "", false},
		{"docker volume ls", "docker volume ls", true},
		{"docker volume inspect data", "docker volume inspect", true},
		{"docker volume rm data", "", false},
		{"docker volume prune", "", false},
		{"docker image ls", "docker image ls", true},
		{"docker image inspect alpine", "docker image inspect", true},
		{"docker image rm alpine", "", false},
		{"docker image prune -a", "", false},
		{"docker network ls", "docker network ls", true},
		{"docker network inspect bridge", "docker network inspect", true},
		{"docker network rm web", "", false},
		{"docker network prune", "", false},
		{"gh repo view", "gh repo view", true},
		{"gh repo", "", false},
		{"gh repo delete acme --yes", "", false},
		{"gh release list", "gh release list", true},
		{"gh release view v1", "gh release view", true},
		{"gh release delete v1", "", false},
		{"gh secret list", "gh secret list", true},
		{"gh secret set TOKEN", "", false},
		{"gh secret delete TOKEN", "", false},
		{"npm run-script test", "npm run-script test", true},
		{"npm run-script", "", false},
		{"npm rum test", "npm rum test", true},
		{"npm urn test", "npm urn test", true},
		{"pnpm run-script build", "pnpm run-script build", true},
		{"pnpm run-script", "", false},
		{"yarn workspace web build", "", false},
		{"yarn workspaces foreach run build", "", false},
		{"yarn workspaces list", "", false},
		// commands that print file content are never learned
		{"cat README.md", "", false},
		{"cat notes", "", false},
		{"head -n 5 notes", "", false},
		{"head notes", "", false},
		{"tail -f log", "", false},
		{"tail log", "", false},
		{"grep -r foo .", "", false},
		{"grep foo notes", "", false},
		{"egrep foo notes", "", false},
		{"fgrep foo notes", "", false},
		{"zgrep foo notes", "", false},
		{"diff a b", "", false},
		{"file notes", "", false},
		{"ag foo", "", false},
		{"less notes", "", false},
		{"more notes", "", false},
		{"xxd notes", "", false},
		{"hexdump notes", "", false},
		{"strings notes", "", false},
		{"od notes", "", false},
		{"tac notes", "", false},
		{"nl notes", "", false},
		{"cut notes", "", false},
		{"zcat notes", "", false},
		{"bat notes", "", false},
		{"bzcat notes", "", false},
		{"xzcat notes", "", false},
		{"lzcat notes", "", false},
		{"zless notes", "", false},
		{"zmore notes", "", false},
		{"bzgrep foo notes", "", false},
		{"xzgrep foo notes", "", false},
		{"zdiff a b", "", false},
		{"ack foo", "", false},
		{"ugrep foo notes", "", false},
		{"sdiff a b", "", false},
		{"diff3 a b c", "", false},
		{"cmp a b", "", false},
		{"paste a b", "", false},
		{"rev notes", "", false},
		{"fold notes", "", false},
		{"fmt notes", "", false},
		{"pr notes", "", false},
		{"expand notes", "", false},
		{"unexpand notes", "", false},
		{"column notes", "", false},
		{"comm a b", "", false},
		{"join a b", "", false},
		{"jq . notes", "", false},
		{"iconv -f utf-8 notes", "", false},
		{"uv run cat notes", "", false},
		{"mytool cat", "", false},
		{"echo hi", "echo", true},
		{"wc -l notes", "wc", true},
		{"stat notes", "stat", true},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			cmds, err := Split(tt.src)
			if err != nil || len(cmds) == 0 {
				t.Fatalf("Split(%q) = %v, %v", tt.src, cmds, err)
			}
			got, ok := Prefix(cmds[0])
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("Prefix(%q) = %q, %v; want %q, %v", tt.src, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}
