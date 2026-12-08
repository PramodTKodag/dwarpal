package bashcmd

import "testing"

func TestPrefix(t *testing.T) {
	tests := []struct {
		src    string
		want   string
		wantOK bool
	}{
		{"npm run test -- --watch", "npm run test", true},
		{"npm run test:unit", "npm run test:unit", true},
		{"npm run", "npm run", true},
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
		{"curl https://example.com", "", false},
		{"./scripts/build.sh", "", false},
		{"rm -rf build", "", false},
		{"CI=1 npm test", "", false},
		{"npx prettier .", "", false},
		{"go test ./... > out.txt", "", false},
		{"echo $(date)", "", false},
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
