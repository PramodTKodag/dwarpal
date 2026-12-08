package redact

import (
	"strings"
	"testing"
	"time"
)

func TestMaskSecrets(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain command", "npm run test -- --watch", "npm run test -- --watch"},
		{"github token", "gh auth login --with-token ghp_abcdefghijklmnopqrstuvwxyz0123456789", "gh auth login --with-token ***"},
		{"fine grained pat", "echo github_pat_11ABCDEFG0123456789_abcdefghijklmnop", "echo ***"},
		{"anthropic key", "curl -H x-api-key:sk-ant-api03-abcdefghijklmnopqrstuv", "curl -H x-api-key:***"},
		{"aws key id", "aws configure set aws_access_key_id AKIAIOSFODNN7EXAMPLE", "aws configure set aws_access_key_id ***"},
		{"slack token", "post xoxb-1234567890-abcdefghij", "post ***"},
		{"dwarpal token", "export X=dwp_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG", "export X=***"},
		{"jwt", "curl -d eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.c2lnbmF0dXJlLXZhbHVl", "curl -d ***"},
		{"env assignment", "DATABASE_PASSWORD=hunter2 ./run.sh", "DATABASE_PASSWORD=*** ./run.sh"},
		{"quoted env assignment", `API_KEY="a b c" make`, "API_KEY=*** make"},
		{"lowercase assignment", "export my_token=abc123", "export my_token=***"},
		{"password flag equals", "mysql --password=hunter2 -u root", "mysql --password=*** -u root"},
		{"token flag space", "deploy --token abc123def", "deploy --token ***"},
		{"bearer header", `curl -H "Authorization: Bearer abcdefgh12345678" https://api.acme.io`, `curl -H "Authorization: Bearer ***" https://api.acme.io`},
		{"url credentials", "git clone https://riya:s3cret@github.com/acme/x.git", "git clone https://***@github.com/acme/x.git"},
		{"email", "git commit --author 'Riya <riya@acme.io>'", "git commit --author 'Riya <***>'"},
		{"scp remote kept", "git clone git@github.com:acme/frontend.git", "git clone git@github.com:acme/frontend.git"},
		{"private key", "echo '-----BEGIN RSA PRIVATE KEY-----\nMIIabc\n-----END RSA PRIVATE KEY-----' > k", "echo '***' > k"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MaskSecrets(tt.in); got != tt.want {
				t.Fatalf("MaskSecrets(%q)\n got %q\nwant %q", tt.in, got, tt.want)
			}
		})
	}
}

const canaryToken = "ghp_CANARY0123456789abcdefghijklmnopqrstu"

func FuzzMaskSecrets(f *testing.F) {
	f.Add("", "")
	f.Add("curl -H 'Authorization: Bearer ", "' https://x")
	f.Add("TOKEN=", " make")
	f.Add("ghp_", "_x")
	f.Fuzz(func(t *testing.T, prefix, suffix string) {
		out := MaskSecrets(prefix + canaryToken + suffix)
		if strings.Contains(out, canaryToken) {
			t.Fatalf("canary token survived: %q", out)
		}
		if again := MaskSecrets(out); again != out {
			t.Fatalf("MaskSecrets not idempotent:\n once  %q\n twice %q", out, again)
		}
	})
}

// TestMaskSecretsLeaks lists inputs whose secret part must never survive. Every fixture is fake.
// Failures name the case only: the masked output is never printed.
func TestMaskSecretsLeaks(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		secret string
	}{
		{"short bearer token", `curl -H "Authorization: Bearer s3cr3t" https://api.acme.io`, "s3cr3t"},
		{"authorization without scheme", `curl -H 'Authorization: s3cr3t' https://api.acme.io`, "s3cr3t"},
		{"authorization without space", `curl -H Authorization:s3cr3t https://api.acme.io`, "s3cr3t"},
		{"proxy authorization basic", `curl -H "Proxy-Authorization: Basic czNjcjN0" https://api.acme.io`, "czNjcjN0"},
		{"authorization upper case", `curl -H "AUTHORIZATION : BEARER s3cr3t" https://api.acme.io`, "s3cr3t"},
		{"api key header", `curl -H "X-Api-Key: s3cr3t" https://api.acme.io`, "s3cr3t"},
		{"auth token header no space", `curl -H "x-auth-token:s3cr3t" https://api.acme.io`, "s3cr3t"},
		{"cookie header", `curl -H "Cookie: sid=s3cr3t; theme=dark" https://api.acme.io`, "s3cr3t"},
		{"authorization unlisted scheme", `curl -H "Authorization: ApiKey hunter2hunter2" https://es.example`, "hunter2hunter2"},
		{"authorization ssws scheme", `curl -H "Authorization: SSWS 00abcdefSecretValue" https://acme.okta.example`, "00abcdefSecretValue"},
		{"authorization ghs scheme", `curl -H "Authorization: ghs s3cr3tvalue" https://api.acme.io`, "s3cr3tvalue"},
		{"authorization single quoted scheme", `curl -H 'Authorization: ApiKey hunter2hunter2' https://es.example`, "hunter2hunter2"},
		{"authorization unquoted header line", "Authorization: ApiKey hunter2hunter2", "hunter2hunter2"},
		{"authorization scheme with spaces in value", `curl -H "Authorization: Custom part1 part2" https://api.acme.io`, "part2"},
		{"proxy authorization unlisted scheme", `curl -H "Proxy-Authorization: ApiKey hunter2hunter2" https://api.acme.io`, "hunter2hunter2"},
		{"authorization no space single quoted", `curl -H 'Authorization:ApiKey hunter2hunter2'`, "hunter2hunter2"},
		{"authorization no space double quoted", `curl -H "Authorization:ApiKey hunter2hunter2" https://es.example`, "hunter2hunter2"},
		{"authorization quoted value yaml", `Authorization: "SSWS 00abcSecret"`, "00abcSecret"},
		{"authorization quoted value single", `Authorization: 'SSWS 00abcSecret'`, "00abcSecret"},
		{"authorization quoted value httpie", `http api.acme.io Authorization:'ApiKey hunter2'`, "hunter2"},
		{"authorization quoted bearer with spaces first word", `Authorization: "Bearer part1 part2"`, "part1"},
		{"authorization quoted bearer with spaces second word", `Authorization: "Bearer part1 part2"`, "part2"},
		{"docker login attached password global flag", "docker -D login -ps3cr3t -u riya", "s3cr3t"},
		{"docker login attached password sudo", "sudo docker login -ps3cr3t registry.acme.io", "s3cr3t"},
		{"docker login separate global flag value", "docker --config /dir login -u riya -p s3cr3t", "s3cr3t"},
		{"docker login context flag value", "docker --context prod login -p s3cr3t", "s3cr3t"},
		{"docker login host flag value", "docker -H tcp://h login -p s3cr3t", "s3cr3t"},
		{"az acr login", "az acr login -n reg -u u -p s3cr3t", "s3cr3t"},
		{"crane auth login", "crane auth login reg -u u -p s3cr3t", "s3cr3t"},
		{"oras login", "oras login -p s3cr3t", "s3cr3t"},
		{"cosign login", "cosign login -p s3cr3t", "s3cr3t"},
		{"regctl registry login", "regctl registry login -p s3cr3t", "s3cr3t"},
		{"oras login attached password", "oras login -ps3cr3t reg.acme.io", "s3cr3t"},
		{"docker login separate password", "docker login -p s3cr3t registry.acme.io", "s3cr3t"},
		{"docker login equals password", "docker login -p=s3cr3t registry.acme.io", "s3cr3t"},
		{"curl bundled user flag", "curl -su riya:pw123 https://x", "pw123"},
		{"curl verbose bundled user flag", "curl -vu riya:pw123", "pw123"},
		{"curl long bundled user flag", "curl -sSLu riya:pw123 https://x", "pw123"},
		{"curl bundled attached user flag", "curl -suriya:pw123 https://x", "pw123"},
		{"docker login attached password", "docker login -ps3cr3t -u riya", "s3cr3t"},
		{"docker login attached password after user", "docker login -u riya -ps3cr3t registry.acme.io", "s3cr3t"},
		{"curl user flag", "curl -u riya:s3cr3t https://api.acme.io", "s3cr3t"},
		{"curl long user flag", "curl --user riya:s3cr3t https://api.acme.io", "s3cr3t"},
		{"json password", `curl -d '{"password":"hunter two","user":"u"}' https://api.acme.io`, "hunter two"},
		{"json api key spaced", `curl -d '{ "api_key" : "hunter two" }' https://api.acme.io`, "hunter two"},
		{"shell escaped json", `curl -d "{\"api_key\":\"hunter two\"}" https://api.acme.io`, "hunter two"},
		{"quote concatenated value", `TOKEN=ab"cd ef"gh make`, "cd ef"},
		{"single quote concatenated value", `TOKEN=ab'cd ef'gh make`, "cd ef"},
		{"backslash escaped space", `TOKEN=ab\ cd make`, `ab\ cd`},
		{"escaped quote in value", `TOKEN="ab\"cd ef" make`, "cd ef"},
		{"unterminated double quote", `TOKEN="ab cd`, "ab cd"},
		{"unterminated single quote", `TOKEN='ab cd`, "ab cd"},
		{"ansi c quoted value", `TOKEN=$'ab\'cd ef' make`, "cd ef"},
		{"password abbreviation", "DB_PASS=s3cr3t ./run.sh", "s3cr3t"},
		{"mysql pwd", "MYSQL_PWD=s3cr3t mysql -u root", "s3cr3t"},
		{"key suffix", "STRIPE_KEY=s3cr3t ./run.sh", "s3cr3t"},
		{"hyphenated api key flag equals", "tool --api-key=s3cr3t run", "s3cr3t"},
		{"client secret flag", "tool --client-secret s3cr3t run", "s3cr3t"},
		{"underscored api key flag", "tool --api_key s3cr3t run", "s3cr3t"},
		{"access token flag", "tool --access-token s3cr3t run", "s3cr3t"},
		{"passphrase flag", "tool --passphrase s3cr3t run", "s3cr3t"},
		{"secret key flag", "tool --secret-key s3cr3t run", "s3cr3t"},
		{"quoted flag value", `deploy --token "s3 cr3t"`, "cr3t"},
		{"short secret flag", "tool -secret s3cr3t run", "s3cr3t"},
		{"at sign in url password", "git clone https://riya:p@ss@github.com/acme/x.git", "p@ss"},
		{"url password with colon", "git clone https://riya:p:ss@github.com/acme/x.git", "p:ss"},
		{"empty url username", "redis-cli -u redis://:s3cr3t@cache.acme.io:6379", "s3cr3t"},
		{"url token as username", "git clone https://s3cr3tvalue@github.com/acme/x.git", "s3cr3tvalue"},
		{"upper case url scheme", "git clone HTTPS://riya:s3cr3t@github.com/acme/x.git", "s3cr3t"},
		{"database url", "psql postgres://app:s3cr3t@db.acme.io/prod", "s3cr3t"},
		{"pgp private key block", "echo '-----BEGIN PGP PRIVATE KEY BLOCK-----\ns3cr3t\n-----END PGP PRIVATE KEY BLOCK-----'", "s3cr3t"},
		{"unterminated private key", "echo '-----BEGIN OPENSSH PRIVATE KEY-----\ns3cr3t", "s3cr3t"},
		{"lower case private key", "echo '-----begin rsa private key-----\ns3cr3t'", "s3cr3t"},
		{"stripe key", "export X=sk_live_abcdefghijklmnop0123", "abcdefghijklmnop0123"},
		{"npm token", "echo npm_abcdefghijklmnopqrstuvwxyz0123456789", "abcdefghijklmnopqrstuvwxyz0123456789"},
		{"hugging face token", "echo hf_abcdefghijklmnopqrstuvwxyzABCDEF", "abcdefghijklmnopqrstuvwxyzABCDEF"},
		{"pypi token", "twine upload -p pypi-AgEIcHlwaS5vcmcCJGFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6", "AgEIcHlwaS5vcmcCJGFiY2RlZmdoaWprbG1ub3BxcnN0dXZ3eHl6"},
		{"google oauth token", "echo ya29.a0AbCdEfGhIjKlMnOpQrStUvWxYz", "a0AbCdEfGhIjKlMnOpQrStUvWxYz"},
		{"sendgrid key", "echo SG.abcdefghijklmnopqrstuv.abcdefghijklmnopqrstuv", "abcdefghijklmnopqrstuv"},
		{"aws role id", "echo AIDAIOSFODNN7EXAMPLE", "AIDAIOSFODNN7EXAMPLE"},
		{"jwe five segments", "curl -d eyJhbGciOiJkaXIifQ.ZW5jcnlwdGVkS2V5.aXZpdml2aXZp.Y2lwaGVydGV4dA.dGFndGFndGFn", "dGFndGFndGFn"},
		{"token split by quotes", "echo ghp_abcdefghij''klmnopqrstuvwxyz0123", "klmnopqrstuvwxyz0123"},
		{"token tail split by quotes", `echo ghp_abcdefghijklmnopqrstuvwxyz""Tail9876`, "Tail9876"},
		{"token split by backslash", `echo ghp_abcdefghij\klmnopqrstuvwxyz0123`, "klmnopqrstuvwxyz0123"},
		{"token split by line continuation", "echo ghp_abcdefghijklmn\\\nopqrstuvwxyz0123", "opqrstuvwxyz0123"},
		{"aws secret access key", "aws configure set aws_secret_access_key wJalrXUtnFEMI/K7MDENG/bPxRfiCYzEXAMPLEKEY", "wJalrXUtnFEMI"},
		{"base64 blob", "echo dGhpcyBpcyBhIHNlY3JldCB0aGF0IGlzIGxvbmcgZW5vdWdoIHRvIGJlIGEgYmxvYg== | base64 -d", "dGhpcyBpcyBhIHNlY3JldCB0aGF0IGlzIGxvbmcgZW5vdWdo"},
		{"unicode email", "git config user.email rïya@acme.io", "rïya"},
		{"npm auth token config", "npm config set //registry.npmjs.org/:_authToken s3cr3t", "s3cr3t"},
		{"mysql attached password", "mysql -u root -ps3cr3t prod", "s3cr3t"},
		{"sshpass password", "sshpass -p s3cr3t ssh riya@devbox", "s3cr3t"},
		{"secret in middle of long string", strings.Repeat("echo ok && ", 500) + "PASSWORD=s3cr3t ./run.sh " + strings.Repeat("echo done; ", 500), "s3cr3t"},
		{"multi line command", "set -e\nexport A=1\nexport API_TOKEN=s3cr3t\n./run.sh\n", "s3cr3t"},
		{"carriage return line", "export A=1\r\nexport API_TOKEN=s3cr3t\r\n./run.sh", "s3cr3t"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := MaskSecrets(tt.in)
			if strings.Contains(out, tt.secret) {
				t.Fatal("secret survived masking")
			}
			if again := MaskSecrets(out); again != out {
				t.Fatal("masking is not idempotent")
			}
		})
	}
}

// TestMaskSecretsKeepsOrdinaryCommands guards against masking so wide that rules cannot be learned.
func TestMaskSecretsKeepsOrdinaryCommands(t *testing.T) {
	for _, in := range []string{
		"git push -u origin main",
		"git push -su origin main",
		"find . -name '*login*' -print",
		"find . -name '*login*' -prune -o -print",
		"find src -name login.go -perm 644",
		"find . -name '*login*' -path ./vendor",
		"gcc login.c -pthread -o login",
		"docker run -p 8080:80 nginx; echo login -p x",
		"docker run -p 8080:80 nginx && echo login -p x",
		"docker ps | grep login -p x",
		"echo Authorization:\nnext line",
		"ls -ltu /tmp",
		"tar -xzvf archive.tgz",
		"curl -vu riya https://api.acme.io",
		"docker run -p 8080:80 acme/api:latest",
		"aws sso login --profile prod",
		"curl -H 'Authorization: Bearer ***' https://api.acme.io/v1 --max-time 5",
		"kubectl port-forward -p 8080 pod/api",
		"mkdir -p /tmp/build/out",
		"ls -p /usr/local",
		"docker run -u 1000 acme/api:latest",
		"git commit --author 'Riya'",
		"curl https://api.acme.io/v1/users?limit=10",
		"ssh git@github.com",
		"git clone ssh://git@github.com/acme/frontend.git",
		"git clone git@github.com:acme/frontend.git",
		"psql --no-password -h db.acme.io",
		"docker login --password-stdin registry.acme.io",
		"git checkout feature/PROJ-1234-add-new-user-onboarding-flow-for-teams",
		"cat /Users/riya/Projects/Frontend2/src/components/Navigation/MobileMenu2/MobileMenuItem.tsx",
		"git show 3f786850e387550fdab836ed7e6dc881de23001b",
		"docker pull acme/api@sha256:3f786850e387550fdab836ed7e6dc881de23001b3f786850e387550fdab836ed",
		"kubectl get secret app-config -n prod",
		"npm run test -- --watch",
	} {
		if got := MaskSecrets(in); got != in {
			t.Errorf("MaskSecrets changed an ordinary command\n in  %q\n got %q", in, got)
		}
	}
}

// TestMaskSecretsStaysLinear feeds adversarial 64 KiB inputs and fails if any pattern goes quadratic.
func TestMaskSecretsStaysLinear(t *testing.T) {
	const size = 1 << 16
	inputs := map[string]string{
		"open quotes":      strings.Repeat(`TOKEN="a `, size/10),
		"assignments":      strings.Repeat("PASSWORD=x ", size/11),
		"key blocks":       strings.Repeat("-----BEGIN PRIVATE KEY-----", size/27),
		"at signs":         strings.Repeat("a@", size/2),
		"scheme prefixes":  strings.Repeat("://a:", size/5),
		"backslashes":      strings.Repeat(`\`, size),
		"word characters":  strings.Repeat("A1b2", size/4),
		"flag lookalikes":  strings.Repeat("--pass ", size/7),
		"colons and dots":  strings.Repeat("a.b:", size/4),
		"header lookalike": strings.Repeat("authorization: ", size/15),
		"split tokens":     strings.Repeat("ghp_a''", size/7),
	}
	for name, in := range inputs {
		start := time.Now()
		MaskSecrets(in)
		if elapsed := time.Since(start); elapsed > 10*time.Second {
			t.Errorf("%s: MaskSecrets took %v on %d bytes", name, elapsed, len(in))
		}
	}
}

// A placeholder can sit next to text that a later pass reads as part of the same value.
// MaskSecrets must still reach a stable result in one call.
func TestMaskSecretsIsStable(t *testing.T) {
	for _, in := range []string{
		"TOKEN=-p\\\"Bearer git@/@{\"password\":'}}mysql $'--token /cookie: -u $''***x{\"password\":-\"git@;-----BEGIN PRIVATE KEY------@key{\"password\":\n/@--token ",
		`{"password":'a'--token b -u c:d`,
		`TOKEN='a'"b"--token c`,
	} {
		once := MaskSecrets(in)
		if twice := MaskSecrets(once); twice != once {
			t.Errorf("not stable:\n once  %q\n twice %q", once, twice)
		}
	}
}

// TestMaskSecretsKeyValueForms covers "key: value" and "key = value" text, login passwords and
// attached flag values. Every fixture is fake and failures never print the masked output.
func TestMaskSecretsKeyValueForms(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"private token header", `curl -H "PRIVATE-TOKEN: s3cr3tPW" https://gitlab.acme.io/api`},
		{"api key header", `curl -H "api-key: s3cr3tPW" https://api.acme.io`},
		{"quoted header value no space", `http GET api.acme.io X-API-Key:"s3cr3tPW"`},
		{"quoted header value", `curl -H 'X-Api-Key: "s3cr3tPW"' https://api.acme.io`},
		{"yaml password", "printf 'db:\n  password: s3cr3tPW\n' > cfg.yml"},
		{"capitalised password", "echo 'Password: s3cr3tPW'"},
		{"heredoc password", "cat <<EOF > cfg.yml\nDB_PASSWORD: s3cr3tPW\nEOF"},
		{"spaced equals", "echo 'PASSWORD = s3cr3tPW' >> cfg.ini"},
		{"scheme after key", `echo "auth_token: Bearer s3cr3tPW"`},
		{"docker login", "docker login -u riya -p s3cr3tPW registry.acme.io"},
		{"podman login", "podman login -u riya -p s3cr3tPW registry.acme.io"},
		{"helm registry login", "helm registry login registry.acme.io -u riya -p s3cr3tPW"},
		{"oc login", "oc login https://cluster.acme.io:6443 -u riya -p s3cr3tPW"},
		{"attached curl user", "curl -uriya:s3cr3tPW https://api.acme.io"},
		{"json pass key", `curl -d '{"pass":"s3cr3tPW"}' https://api.acme.io`},
		{"json pwd key", `curl -d '{"pwd":"s3cr3tPW"}' https://api.acme.io`},
		{"json nested credentials", `curl -d '{"credentials":{"aws":"s3cr3tPW"}}' https://api.acme.io`},
		{"json nested credentials then sibling", `curl -d '{"credentials":{"aws":{"id":"s3cr3tPW"}},"x":1}' https://api.acme.io`},
		{"json credentials array", `curl -d '{"credentials":["s3cr3tPW","other"]}' https://api.acme.io`},
		{"slack app token", "export X=xapp-1-A0123456789-1234567890123-s3cr3tPWabcdef"},
		{"azure sas signature", "azcopy copy 'https://acme.blob.core.windows.net/c?sv=2021&sig=s3cr3tPW&se=2027' ."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := MaskSecrets(tt.in)
			if strings.Contains(out, "s3cr3tPW") {
				t.Fatal("secret survived masking")
			}
			if again := MaskSecrets(out); again != out {
				t.Fatal("masking is not idempotent")
			}
		})
	}
}

func TestMaskSecretsKeyValueFormsStayReadable(t *testing.T) {
	for _, in := range []string{
		"docker run acme/token:latest",
		"curl -u riya https://api.acme.io",
		"echo done: ok",
		"make design=dark",
		"git log --format=%an:%s",
		"helm registry login registry.acme.io --password-stdin",
		"ssh -o StrictHostKeyChecking=no devbox",
	} {
		if got := MaskSecrets(in); got != in {
			t.Errorf("MaskSecrets changed an ordinary command\n in  %q\n got %q", in, got)
		}
	}
}
