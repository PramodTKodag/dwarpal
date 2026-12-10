package export

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/PramodTKodag/dwarpal/internal/rules"
)

// ErrInvalidSettings means an existing settings file is not a plain JSON object Dwarpal can merge
// into: comments, a byte order mark, trailing commas, duplicate keys, trailing data, a non-object
// top level, wrongly typed permissions or nesting beyond maxDepth. Export stops instead of
// overwriting the file. Errors name a key or byte offset, never a value from the file.
var ErrInvalidSettings = errors.New("invalid settings file")

// maxDepth bounds nesting, counting the top-level object as one level, so a hostile file cannot
// exhaust the stack.
const maxDepth = 64

// jsonWhitespace is the whitespace JSON allows between tokens. Unicode spaces such as U+00A0 are
// not JSON whitespace, so a file holding only those is rejected instead of treated as empty.
const jsonWhitespace = " \t\r\n"

// object is a JSON object that remembers key order. Values are *object, []any, string,
// json.Number, bool or nil.
type object struct {
	keys   []string
	values map[string]any
}

func newObject() *object { return &object{values: map[string]any{}} }

func (o *object) get(key string) (any, bool) {
	v, ok := o.values[key]
	return v, ok
}

// set replaces the value of an existing key in place, or appends a new key.
func (o *object) set(key string, v any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = v
}

// childObject returns the object stored under key, or a new detached object when key is absent.
// The caller attaches a new object with parent.set once it has content.
func childObject(parent *object, key string) (*object, error) {
	v, ok := parent.get(key)
	if !ok {
		return newObject(), nil
	}
	child, ok := v.(*object)
	if !ok {
		return nil, fmt.Errorf("%w: %s is not an object", ErrInvalidSettings, key)
	}
	return child, nil
}

// parseObject decodes a settings file. Empty or JSON-whitespace-only input is an empty object.
// Invalid UTF-8 inside strings becomes U+FFFD, as encoding/json does.
func parseObject(data []byte) (*object, error) {
	if len(bytes.Trim(data, jsonWhitespace)) == 0 {
		return newObject(), nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, syntaxError(dec)
	}
	if tok != json.Delim('{') {
		return nil, fmt.Errorf("%w: top level is not an object", ErrInvalidSettings)
	}
	root, err := parseObjectBody(dec, 1)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: data after the top-level object", ErrInvalidSettings)
	}
	return root, nil
}

// syntaxError reports where decoding stopped. The decoder's own message quotes input characters,
// which may belong to a secret, so it is dropped.
func syntaxError(dec *json.Decoder) error {
	return fmt.Errorf("%w: malformed JSON near byte %d", ErrInvalidSettings, dec.InputOffset())
}

// parseValue reads one value. depth is the number of containers enclosing it.
func parseValue(dec *json.Decoder, depth int) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, syntaxError(dec)
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		return tok, nil // string, json.Number, bool or nil
	}
	if depth >= maxDepth {
		return nil, fmt.Errorf("%w: nested deeper than %d levels", ErrInvalidSettings, maxDepth)
	}
	if delim == '{' {
		return parseObjectBody(dec, depth+1)
	}
	return parseArrayBody(dec, depth+1) // the decoder yields only '{' or '[' here
}

// parseObjectBody reads the members after '{'. depth counts the object itself.
func parseObjectBody(dec *json.Decoder, depth int) (*object, error) {
	obj := newObject()
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, syntaxError(dec)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, syntaxError(dec)
		}
		if _, dup := obj.values[key]; dup {
			return nil, fmt.Errorf("%w: duplicate key %q", ErrInvalidSettings, key)
		}
		val, err := parseValue(dec, depth)
		if err != nil {
			return nil, err
		}
		obj.set(key, val)
	}
	if _, err := dec.Token(); err != nil { // closing '}'
		return nil, syntaxError(dec)
	}
	return obj, nil
}

// parseArrayBody reads the elements after '['. depth counts the array itself.
func parseArrayBody(dec *json.Decoder, depth int) ([]any, error) {
	arr := []any{}
	for dec.More() {
		val, err := parseValue(dec, depth)
		if err != nil {
			return nil, err
		}
		arr = append(arr, val)
	}
	if _, err := dec.Token(); err != nil { // closing ']'
		return nil, syntaxError(dec)
	}
	return arr, nil
}

// encode writes root with 2-space indentation and a trailing newline.
func encode(root *object) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeValue(&buf, root, 0); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func writeValue(buf *bytes.Buffer, v any, depth int) error {
	switch t := v.(type) {
	case *object:
		return writeObject(buf, t, depth)
	case []any:
		return writeArray(buf, t, depth)
	case string:
		return writeString(buf, t)
	case json.Number:
		buf.WriteString(t.String())
	case bool:
		if t {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case nil:
		buf.WriteString("null")
	default:
		return fmt.Errorf("encode settings: unsupported value %T", v)
	}
	return nil
}

func writeObject(buf *bytes.Buffer, o *object, depth int) error {
	if len(o.keys) == 0 {
		buf.WriteString("{}")
		return nil
	}
	buf.WriteString("{\n")
	for i, key := range o.keys {
		writeIndent(buf, depth+1)
		if err := writeString(buf, key); err != nil {
			return err
		}
		buf.WriteString(": ")
		if err := writeValue(buf, o.values[key], depth+1); err != nil {
			return err
		}
		if i < len(o.keys)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	writeIndent(buf, depth)
	buf.WriteByte('}')
	return nil
}

func writeArray(buf *bytes.Buffer, arr []any, depth int) error {
	if len(arr) == 0 {
		buf.WriteString("[]")
		return nil
	}
	buf.WriteString("[\n")
	for i, elem := range arr {
		writeIndent(buf, depth+1)
		if err := writeValue(buf, elem, depth+1); err != nil {
			return err
		}
		if i < len(arr)-1 {
			buf.WriteByte(',')
		}
		buf.WriteByte('\n')
	}
	writeIndent(buf, depth)
	buf.WriteByte(']')
	return nil
}

func writeIndent(buf *bytes.Buffer, depth int) {
	for range depth {
		buf.WriteString("  ")
	}
}

// writeString writes s as a JSON string without HTML escaping, so "<" stays readable. Every rune
// that is not graphic (C1 controls, zero-width, bidi and other format runes, private use) is
// written as a \uXXXX escape, as a UTF-16 surrogate pair above the basic plane: the JSON value
// is the same, but a reviewer reading the file or diff.patch sees the rune instead of text that
// is hidden or reordered.
func writeString(buf *bytes.Buffer, s string) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return fmt.Errorf("encode settings string: %w", err)
	}
	// The encoder already escaped quotes, backslashes and C0 controls and replaced invalid
	// UTF-8, so every rune left is either graphic or safe to escape on its own.
	for _, r := range string(bytes.TrimSuffix(tmp.Bytes(), []byte("\n"))) {
		if unicode.IsGraphic(r) {
			buf.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(buf, `\u%04x`, unit)
		}
	}
	return nil
}

// mergePermissions adds add to permissions.allow/ask/deny of root. It creates the permissions
// object only when there is something to put in it.
func mergePermissions(root *object, add rules.Set) error {
	perms, err := childObject(root, "permissions")
	if err != nil {
		return err
	}
	lists := []struct {
		key   string
		rules []rules.Rule
	}{
		{"allow", add.Allow},
		{"ask", add.Ask},
		{"deny", add.Deny},
	}
	for _, l := range lists {
		if err := mergeRuleList(perms, l.key, l.rules); err != nil {
			return err
		}
	}
	if len(perms.keys) > 0 {
		root.set("permissions", perms)
	}
	return nil
}

// mergeRuleList unions the existing string list under key with add, then sorts and dedups.
// Existing entries are never removed. Rule text is forced to valid UTF-8 because the JSON
// decoder does the same on re-read; without this a re-run would not be byte-identical.
func mergeRuleList(perms *object, key string, add []rules.Rule) error {
	existing, present := perms.get(key)
	merged, err := stringList(existing, present, key)
	if err != nil {
		return err
	}
	for i, r := range add {
		text, err := canonicalRuleText(r)
		if err != nil {
			return fmt.Errorf("permissions.%s: added rule %d: %w", key, i, err)
		}
		merged = append(merged, text)
	}
	if !present && len(merged) == 0 {
		return nil
	}
	slices.Sort(merged)
	merged = slices.Compact(merged)
	out := make([]any, 0, len(merged))
	for _, s := range merged {
		out = append(out, s)
	}
	perms.set(key, out)
	return nil
}

// stringList returns the strings of an existing permissions list.
func stringList(v any, present bool, key string) ([]string, error) {
	if !present {
		return nil, nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: permissions.%s is not an array", ErrInvalidSettings, key)
	}
	out := make([]string, 0, len(arr))
	for _, elem := range arr {
		s, ok := elem.(string)
		if !ok {
			return nil, fmt.Errorf("%w: permissions.%s holds a non-string value", ErrInvalidSettings, key)
		}
		out = append(out, s)
	}
	return out, nil
}

// canonicalRuleText returns the text written for a rule Dwarpal adds. The text must parse back
// to the same rule, so Claude Code reads exactly the rule replay checked; anything else fails
// closed. The error never carries the rule text.
func canonicalRuleText(r rules.Rule) (string, error) {
	text := r.String()
	if parsed, err := rules.Parse(text); err != nil || parsed != r {
		return "", fmt.Errorf("rule does not parse back to itself: %w", rules.ErrInvalidRule)
	}
	return strings.ToValidUTF8(text, "�"), nil
}

// presentKeys returns the keys o holds, in the order of keys.
func presentKeys(o *object, keys []string) []string {
	var out []string
	for _, k := range keys {
		if _, ok := o.get(k); ok {
			out = append(out, k)
		}
	}
	return out
}

// setStrings sets each value on o, skipping keys that already hold it, and reports the keys it
// changed in input order.
func setStrings(o *object, vars []EnvVar) []KeyChange {
	var changes []KeyChange
	for _, v := range vars {
		old, ok := o.get(v.Name)
		if ok && old == v.Value {
			continue
		}
		o.set(v.Name, v.Value)
		changes = append(changes, KeyChange{Key: v.Name, Replaced: ok})
	}
	return changes
}
