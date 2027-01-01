package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Helpers for writing TRaSH-Guides JSON files so that a pull request only
// shows what really changed. The guide files are formatted by hand and by
// Prettier, not all the same way, so an unchanged value is always written
// back from its original text; only a changed value is written anew, in the
// style most guide files use.

// jsonMember is one member of a JSON object in a file: where its key
// starts and where its value starts and ends, as byte offsets in the file.
type jsonMember struct {
	Key      string
	KeyStart int
	ValStart int
	ValEnd   int
}

// jsonElem is one element of a JSON array in a file, as byte offsets.
type jsonElem struct {
	Start int
	End   int
}

func skipJSONSpace(data []byte, i int, also byte) int {
	for i < len(data) {
		c := data[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || (also != 0 && c == also) {
			i++
			continue
		}
		break
	}
	return i
}

// objectMembers returns the members of the JSON object that starts at
// offset start in data, with offsets into data.
func objectMembers(data []byte, start int) ([]jsonMember, int, error) {
	start = skipJSONSpace(data, start, 0)
	dec := json.NewDecoder(bytes.NewReader(data[start:]))
	tok, err := dec.Token()
	if err != nil {
		return nil, 0, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, 0, fmt.Errorf("not a JSON object")
	}
	var out []jsonMember
	for dec.More() {
		keyStart := skipJSONSpace(data, start+int(dec.InputOffset()), ',')
		kt, err := dec.Token()
		if err != nil {
			return nil, 0, err
		}
		key, ok := kt.(string)
		if !ok {
			return nil, 0, fmt.Errorf("bad object key")
		}
		valStart := skipJSONSpace(data, start+int(dec.InputOffset()), ':')
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, 0, err
		}
		out = append(out, jsonMember{Key: key, KeyStart: keyStart, ValStart: valStart, ValEnd: start + int(dec.InputOffset())})
	}
	if _, err := dec.Token(); err != nil {
		return nil, 0, err
	}
	return out, start + int(dec.InputOffset()), nil
}

// arrayElems returns the elements of the JSON array that starts at offset
// start in data, with offsets into data.
func arrayElems(data []byte, start int) ([]jsonElem, int, error) {
	start = skipJSONSpace(data, start, 0)
	dec := json.NewDecoder(bytes.NewReader(data[start:]))
	tok, err := dec.Token()
	if err != nil {
		return nil, 0, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, 0, fmt.Errorf("not a JSON array")
	}
	var out []jsonElem
	for dec.More() {
		s := skipJSONSpace(data, start+int(dec.InputOffset()), ',')
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, 0, err
		}
		out = append(out, jsonElem{Start: s, End: start + int(dec.InputOffset())})
	}
	if _, err := dec.Token(); err != nil {
		return nil, 0, err
	}
	return out, start + int(dec.InputOffset()), nil
}

func findMember(members []jsonMember, key string) int {
	for i, m := range members {
		if m.Key == key {
			return i
		}
	}
	return -1
}

// lineIndent is the whitespace before offset i on its line.
func lineIndent(data []byte, i int) string {
	j := i
	for j > 0 && (data[j-1] == ' ' || data[j-1] == '\t') {
		j--
	}
	return string(data[j:i])
}

func splice(data []byte, from, to int, with []byte) []byte {
	out := make([]byte, 0, len(data)-(to-from)+len(with))
	out = append(out, data[:from]...)
	out = append(out, with...)
	return append(out, data[to:]...)
}

// setMemberValue replaces a member's value.
func setMemberValue(data []byte, m jsonMember, value []byte) []byte {
	return splice(data, m.ValStart, m.ValEnd, value)
}

// removeMember removes member i of an object, keeping the commas right.
// objStart and objEnd are the object's own offsets ({ and after }).
func removeMember(data []byte, members []jsonMember, i int, objStart, objEnd int) []byte {
	switch {
	case len(members) == 1:
		return splice(data, skipJSONSpace(data, objStart, 0), objEnd, []byte("{}"))
	case i == 0:
		return splice(data, members[0].KeyStart, members[1].KeyStart, nil)
	default:
		return splice(data, members[i-1].ValEnd, members[i].ValEnd, nil)
	}
}

// removeElem removes element i of an array, keeping the commas right.
func removeElem(data []byte, elems []jsonElem, i int) []byte {
	switch {
	case len(elems) == 1:
		return splice(data, elems[0].Start, elems[0].End, nil)
	case i == 0:
		return splice(data, elems[0].Start, elems[1].Start, nil)
	default:
		return splice(data, elems[i-1].End, elems[i].End, nil)
	}
}

// insertMember adds a member after member `after` (-1 puts it first). The
// new member gets the indent of its neighbour; value must already be
// written for that indent.
func insertMember(data []byte, members []jsonMember, after int, key string, value []byte) []byte {
	entry := append(append(guideString(key), ": "...), value...)
	if after < 0 {
		ind := lineIndent(data, members[0].KeyStart)
		return splice(data, members[0].KeyStart, members[0].KeyStart, append(append(entry, ",\n"...), ind...))
	}
	ind := lineIndent(data, members[after].KeyStart)
	return splice(data, members[after].ValEnd, members[after].ValEnd, append([]byte(",\n"+ind), entry...))
}

// writeObjectMembers writes an object with each member on its own line.
// ind is the indent of the line the object starts on.
func writeObjectMembers(keys []string, values [][]byte, ind string) []byte {
	if len(keys) == 0 {
		return []byte("{}")
	}
	var b bytes.Buffer
	b.WriteString("{\n")
	for i := range keys {
		b.WriteString(ind + "  ")
		b.Write(guideString(keys[i]))
		b.WriteString(": ")
		b.Write(values[i])
		if i < len(keys)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString(ind)
	b.WriteByte('}')
	return b.Bytes()
}

// writeArrayElements writes an array with each element on its own line.
func writeArrayElements(elems [][]byte, ind string) []byte {
	if len(elems) == 0 {
		return []byte("[]")
	}
	var b bytes.Buffer
	b.WriteString("[\n")
	for i, e := range elems {
		b.WriteString(ind + "  ")
		b.Write(e)
		if i < len(elems)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString(ind)
	b.WriteByte(']')
	return b.Bytes()
}

// guideString encodes a string the way the guide files do: HTML characters
// such as < and & are kept as they are.
func guideString(s string) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimRight(b.Bytes(), "\n")
}

// guideValue encodes a simple value (number, bool, string).
func guideValue(v any) []byte {
	if s, ok := v.(string); ok {
		return guideString(s)
	}
	out, _ := json.Marshal(v)
	return out
}

// guideStringPairs writes an object of string values, one per line.
func guideStringPairs(keys, values []string, ind string) []byte {
	vals := make([][]byte, len(values))
	for i, v := range values {
		vals[i] = guideString(v)
	}
	return writeObjectMembers(keys, vals, ind)
}

// guideInlinePairs writes a small object of string values on one line,
// as the guide writes trash_quality_definition.
func guideInlinePairs(keys, values []string) []byte {
	if len(keys) == 0 {
		return []byte("{}")
	}
	var b bytes.Buffer
	b.WriteString("{ ")
	for i := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		b.Write(guideString(keys[i]))
		b.WriteString(": ")
		b.Write(guideString(values[i]))
	}
	b.WriteString(" }")
	return b.Bytes()
}

// guideQualityItems writes a profile's items the way most guide profiles
// do: a plain quality on one line, a group over several lines with its
// qualities on one line.
func guideQualityItems(items []QualityItem, ind string) []byte {
	if len(items) == 0 {
		return []byte("[]")
	}
	elems := make([][]byte, len(items))
	for i, q := range items {
		if len(q.Items) == 0 {
			var b bytes.Buffer
			b.WriteString(`{ "name": `)
			b.Write(guideString(q.Name))
			b.WriteString(`, "allowed": `)
			b.Write(guideValue(q.Allowed))
			b.WriteString(" }")
			elems[i] = b.Bytes()
			continue
		}
		var list bytes.Buffer
		list.WriteByte('[')
		for j, n := range q.Items {
			if j > 0 {
				list.WriteString(", ")
			}
			list.Write(guideString(n))
		}
		list.WriteByte(']')
		elems[i] = writeObjectMembers([]string{"name", "allowed", "items"},
			[][]byte{guideString(q.Name), guideValue(q.Allowed), list.Bytes()}, ind+"  ")
	}
	return writeArrayElements(elems, ind)
}

// sameGuideJSON reports whether two JSON texts hold the same value with the same
// key order, whatever the spacing.
func sameGuideJSON(a, b []byte) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return false
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

// lineDiff returns a unified-style diff of two texts with three lines of
// context, or "" when they are equal.
func lineDiff(before, after string) string {
	if before == after {
		return ""
	}
	a := strings.Split(strings.TrimSuffix(before, "\n"), "\n")
	b := strings.Split(strings.TrimSuffix(after, "\n"), "\n")
	if before == "" {
		a = nil
	}
	// Trim the common start and end so the table stays small.
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	type op struct {
		kind byte
		text string
	}
	var ops []op
	if len(ma)*len(mb) > 4_000_000 {
		for _, l := range ma {
			ops = append(ops, op{'-', l})
		}
		for _, l := range mb {
			ops = append(ops, op{'+', l})
		}
	} else {
		// Longest common subsequence over the middle part.
		n, m := len(ma), len(mb)
		t := make([][]int, n+1)
		for i := range t {
			t[i] = make([]int, m+1)
		}
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if ma[i] == mb[j] {
					t[i][j] = t[i+1][j+1] + 1
				} else if t[i+1][j] >= t[i][j+1] {
					t[i][j] = t[i+1][j]
				} else {
					t[i][j] = t[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < n && j < m {
			switch {
			case ma[i] == mb[j]:
				ops = append(ops, op{' ', ma[i]})
				i++
				j++
			case t[i+1][j] >= t[i][j+1]:
				ops = append(ops, op{'-', ma[i]})
				i++
			default:
				ops = append(ops, op{'+', mb[j]})
				j++
			}
		}
		for ; i < n; i++ {
			ops = append(ops, op{'-', ma[i]})
		}
		for ; j < m; j++ {
			ops = append(ops, op{'+', mb[j]})
		}
	}
	// Context around the changed part.
	var out strings.Builder
	start := pre - 3
	if start < 0 {
		start = 0
	}
	if start > 0 {
		out.WriteString("...\n")
	}
	for k := start; k < pre; k++ {
		out.WriteString("  " + a[k] + "\n")
	}
	for _, o := range ops {
		out.WriteByte(o.kind)
		out.WriteString(" " + o.text + "\n")
	}
	end := len(a) - suf + 3
	if end > len(a) {
		end = len(a)
	}
	for k := len(a) - suf; k < end; k++ {
		out.WriteString("  " + a[k] + "\n")
	}
	if end < len(a) {
		out.WriteString("...\n")
	}
	return out.String()
}
