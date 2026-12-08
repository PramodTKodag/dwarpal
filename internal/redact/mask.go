package redact

import (
	"math"
	"regexp"
	"strings"
)

const masked = "***"

// Shell words. A value is one word as the shell reads it: quoted, escaped and plain parts may
// follow each other without whitespace ("ab"cd ef"gh" is one word). The first part may be an
// unterminated quote, which runs to the end of the input so a truncated secret is still hidden.
// Later parts must be terminated, so a closing quote that belongs to an enclosing string is not
// mistaken for the start of a new one.
const (
	escapedChar     = `\\[\s\S]`
	doubleQuoted    = `"(?:[^"\\]|\\[\s\S])*"`
	singleQuoted    = `'[^']*'`
	ansiCQuoted     = `\$'(?:[^'\\]|\\[\s\S])*'`
	plainChar       = `[^\s"'\\]`
	openDoubleQuote = `"(?:[^"\\]|\\[\s\S])*(?:"|$)`
	openSingleQuote = `'[^']*(?:'|$)`
	openAnsiCQuote  = `\$'(?:[^'\\]|\\[\s\S])*(?:'|$)`

	wordPart   = doubleQuoted + `|` + singleQuoted + `|` + ansiCQuoted + `|` + escapedChar + `|` + plainChar
	wordStart  = openAnsiCQuote + `|` + openDoubleQuote + `|` + openSingleQuote + `|` + escapedChar + `|` + plainChar
	shellValue = `(?:` + wordStart + `)(?:` + wordPart + `)*`
	// flagValue is a shellValue that does not start with "-", so "--no-password -h host" keeps "-h".
	flagValue = `(?:` + openAnsiCQuote + `|` + openDoubleQuote + `|` + openSingleQuote + `|` + escapedChar +
		`|[^\s"'\\-])(?:` + wordPart + `)*`
)

// credentialWords name things that hold secrets, as part of a variable, flag or JSON key.
const credentialWords = `password|passwd|passphrase|secret|secret[-_]?key|token|api[-_]?key|access[-_]?key|private[-_]?key|credentials?|pass|pwd`

// tokenPatterns match well-known credential formats anywhere in a string.
var tokenPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----|$)`),
	regexp.MustCompile(`(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`glpat-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`[sr]k_(?:live|test)_[A-Za-z0-9]{10,}`),
	regexp.MustCompile(`xox[abposr]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`xapp-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`(?:AKIA|ASIA|ABIA|ACCA|AGPA|AIDA|AIPA|ANPA|ANVA|AROA)[0-9A-Z]{16}`),
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`),
	regexp.MustCompile(`ya29\.[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`SG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`npm_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`hf_[A-Za-z0-9]{30,}`),
	regexp.MustCompile(`pypi-[A-Za-z0-9_-]{50,}`),
	regexp.MustCompile(`dwp_[A-Za-z0-9_-]{20,}`),
	// JWTs and JWEs: three to five dot-separated segments.
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]*){0,2}`),
}

// shellWords splits input on whitespace, treating backslash-newline as part of a word.
var shellWords = regexp.MustCompile(`(?:\\\r?\n|\S)+`)

// shellQuoting removes the quoting and line continuations the shell drops when it reads a word.
var shellQuoting = strings.NewReplacer("\\\r\n", "", "\\\n", "", `\`, "", `"`, "", `'`, "")

// secretAssignment matches NAME=value where NAME looks like a credential variable, flag or query parameter.
var secretAssignment = regexp.MustCompile(
	`(?i)([A-Za-z0-9_]*(?:(?:` + credentialWords + `|signature|cookie)[A-Za-z0-9_]*|KEY|SIG)=)(` + shellValue + `)`)

// secretFlag matches --token value, -secret value and similar flags that take their value as the next word.
var secretFlag = regexp.MustCompile(
	`(?i)(--?[A-Za-z0-9_-]*?(?:` + credentialWords + `)\s+)(` + flagValue + `)`)

// npmAuthKey matches npm config keys such as "//registry.npmjs.org/:_authToken s3cr3t".
var npmAuthKey = regexp.MustCompile(`(?i)(:_[a-z]*(?:auth|password)[a-z]*\s+)(` + shellValue + `)`)

// nestedJSON matches an object or array value, with up to two levels of nesting inside it.
const nestedJSON = `\{(?:[^{}]|\{(?:[^{}]|\{[^{}]*\})*\})*\}|\[(?:[^\[\]]|\[(?:[^\[\]]|\[[^\[\]]*\])*\])*\]`

// jsonSecret matches "key": "value" pairs, also when the JSON sits inside an escaped shell string.
var jsonSecret = regexp.MustCompile(
	`(?i)(\\?["'][A-Za-z0-9_.-]*(?:` + credentialWords + `|authorization|cookie)[A-Za-z0-9_.-]*\\?["']\s*[:=]\s*)` +
		`(\\"[^"]*?\\"|"(?:[^"\\]|\\[\s\S])*(?:"|$)|'[^']*(?:'|$)|` + nestedJSON + `|[^\s,}\]"']+)`)

// authSchemes are the authorization schemes kept readable in front of a masked value.
const authSchemes = `(?:bearer|basic|digest|token|negotiate)`

// authorizationHeader matches "Authorization: <credentials>" and "Proxy-Authorization: ..." headers,
// with or without a space after the colon and with the value optionally quoted. The scheme is open
// ended (ApiKey, SSWS, ghs, ...), so the whole value up to the end of the quoted header or the line
// is masked; only a known scheme word is kept. The colon never reaches across a line break.
var authorizationHeader = regexp.MustCompile(
	`(?i)([a-z0-9-]*authorization[ \t]*:[ \t]*["']?(?:` + authSchemes + `\s+)?)([^"'\r\n]+)`)

// credentialHeader matches "X-Api-Key: value" style headers that carry credentials, with or without
// an auth scheme. Its value is one word, since these headers do not take open-ended schemes.
var credentialHeader = regexp.MustCompile(
	`(?i)(x-[a-z0-9-]*(?:key|token|secret|auth|password|credential|signature)[a-z0-9-]*[ \t]*:[ \t]*` +
		`(?:` + authSchemes + `\s+)?)([^\s"']+)`)

// keyValueSecret matches "key: value" and "key = value" text (YAML, INI, headers) where the key
// names a credential. The value may be quoted and may follow an auth scheme.
var keyValueSecret = regexp.MustCompile(
	`(?i)((?:^|[\s"'{,;(])[A-Za-z0-9_.-]*(?:` + credentialWords + `)[A-Za-z0-9_.-]*\s*[:=]\s*` +
		`(?:` + authSchemes + `\s+)?)(` + shellValue + `)`)

// cookieHeader matches Cookie and Set-Cookie values, which hold several name=value pairs.
var cookieHeader = regexp.MustCompile(`(?i)((?:set-)?cookie\s*:\s*)([^"'\r\n]+)`)

// authHeader matches bare HTTP authorization values outside a recognised header.
var authHeader = regexp.MustCompile(`(?i)((?:authorization:\s*)?(?:bearer|basic|token)\s+)([A-Za-z0-9._~+/=-]{8,})`)

// userFlag matches curl-style --user and -u flags. The value is masked only when it holds a
// "user:password" pair, so "git push -u origin" and "docker run -u 1000" stay readable. The short
// flag may end a bundle ("curl -sSLu user:pw").
var userFlag = regexp.MustCompile(
	`(?i)((?:^|\s)(?:(?:--user|--proxy-user)(?:=|\s+)|-[A-Za-z]*u\s*))(` + shellValue + `)`)

// loginTools are the tools whose "login" subcommand takes the password as -p.
const loginTools = `docker|podman|buildah|nerdctl|skopeo|crane|oras|cosign|regctl|oc|helm|cf|az`

// passwordArg matches passwords given as command arguments: "mysql -pSECRET", "sshpass -p SECRET",
// "docker login -u name -p SECRET". "login" counts only after a login tool in the same command
// segment (global flags and subcommands such as "az acr" may sit between), so
// "find . -name '*login*' -perm 644" and "gcc login.c -pthread" stay readable.
var passwordArg = regexp.MustCompile(
	`(\b(?:mysql\w*|mariadb\w*)\b[^\n;|&]*?\s-p|\bsshpass\b[^\n;|&]*?\s-p\s*|` +
		`\b(?:` + loginTools + `)\b[^\n;|&]*?\slogin\b[^\n;|&]*?\s-p(?:=|\s*))(` + shellValue + `)`)

// urlCredentials matches user:password@ inside URLs. The password may hold "@" and ":".
var urlCredentials = regexp.MustCompile(`(://)[^/\s:@]*:[^/\s]*@`)

// urlToken matches a lone credential in http(s) userinfo ("https://TOKEN@host"). Other schemes keep
// their user name, which is not secret ("ssh://git@host").
var urlToken = regexp.MustCompile(`(?i)(https?://)[^/\s:@]+@`)

// email matches email addresses, including non-ASCII ones.
var email = regexp.MustCompile(`[\p{L}\p{N}._%+-]+@[\p{L}\p{N}-]+(?:\.[\p{L}\p{N}-]+)*\.\p{L}{2,}`)

// blobCandidate matches long runs that could be base64 or other random secrets.
var blobCandidate = regexp.MustCompile(`[A-Za-z0-9+/_=-]{40,}`)

const (
	// minBlobEntropy is the Shannon entropy in bits per character above which a mixed-case alphanumeric
	// run is treated as random. Random base64 scores about 5, file paths and branch names stay below 4.4.
	minBlobEntropy = 4.6
	// scpUser is the shared user of git remotes ("git@github.com:acme/x.git"); it is not an email address.
	scpUser = "git@"
)

// maxMaskPasses bounds how often MaskSecrets repeats itself before giving up.
const maxMaskPasses = 4

// MaskSecrets replaces secret-looking substrings and email addresses with "***". It repeats until
// the text stops changing, because a placeholder can sit next to text that then reads as part of
// a value. The result is therefore stable: masking it again changes nothing. Text that does not
// settle is replaced entirely.
func MaskSecrets(s string) string {
	for range maxMaskPasses {
		next := maskOnce(s)
		if next == s {
			return s
		}
		s = next
	}
	return masked
}

func maskOnce(s string) string {
	s = maskSplitTokens(s)
	s = maskTokenPatterns(s)
	s = npmAuthKey.ReplaceAllString(s, "${1}"+masked)
	s = jsonSecret.ReplaceAllString(s, "${1}"+masked)
	s = secretAssignment.ReplaceAllString(s, "${1}"+masked)
	s = secretFlag.ReplaceAllString(s, "${1}"+masked)
	s = authorizationHeader.ReplaceAllString(s, "${1}"+masked)
	s = credentialHeader.ReplaceAllString(s, "${1}"+masked)
	s = keyValueSecret.ReplaceAllString(s, "${1}"+masked)
	s = cookieHeader.ReplaceAllString(s, "${1}"+masked)
	s = authHeader.ReplaceAllString(s, "${1}"+masked)
	s = userFlag.ReplaceAllStringFunc(s, maskUserFlag)
	s = passwordArg.ReplaceAllString(s, "${1}"+masked)
	s = urlCredentials.ReplaceAllString(s, "${1}"+masked+"@")
	s = urlToken.ReplaceAllString(s, "${1}"+masked+"@")
	s = maskEmails(s)
	return maskBlobs(s)
}

func maskTokenPatterns(s string) string {
	for _, p := range tokenPatterns {
		s = p.ReplaceAllString(s, masked)
	}
	return s
}

// maskSplitTokens finds tokens the shell would join from several quoted or escaped pieces
// ("ghp_abc”def") and masks the joined word. Words without a token are left as written.
func maskSplitTokens(s string) string {
	return shellWords.ReplaceAllStringFunc(s, func(word string) string {
		if !strings.ContainsAny(word, `"'\`) {
			return word
		}
		joined := shellQuoting.Replace(word)
		if hidden := maskTokenPatterns(joined); hidden != joined {
			return hidden
		}
		return word
	})
}

func maskUserFlag(match string) string {
	parts := userFlag.FindStringSubmatch(match)
	if !strings.Contains(parts[2], ":") {
		return match
	}
	return parts[1] + masked
}

// maskEmails masks email addresses but keeps scp-style git remotes ("git@host:path"), whose "git" user
// is a shared account and not a person.
func maskEmails(s string) string {
	return email.ReplaceAllStringFunc(s, func(match string) string {
		if strings.HasPrefix(match, scpUser) {
			return match
		}
		return masked
	})
}

// maskBlobs masks long mixed-case, random-looking runs such as base64 secrets. Hex digests have no
// upper case, paths start with "/" and carry low entropy, so none of them match.
func maskBlobs(s string) string {
	return blobCandidate.ReplaceAllStringFunc(s, func(run string) string {
		if looksRandom(run) {
			return masked
		}
		return run
	})
}

func looksRandom(run string) bool {
	if run[0] == '/' {
		return false
	}
	var lower, upper, digit bool
	counts := map[byte]int{}
	for i := range len(run) {
		c := run[i]
		counts[c]++
		switch {
		case 'a' <= c && c <= 'z':
			lower = true
		case 'A' <= c && c <= 'Z':
			upper = true
		case '0' <= c && c <= '9':
			digit = true
		}
	}
	if !lower || !upper || !digit {
		return false
	}
	var entropy float64
	for _, n := range counts {
		p := float64(n) / float64(len(run))
		entropy -= p * math.Log2(p)
	}
	return entropy >= minBlobEntropy
}
