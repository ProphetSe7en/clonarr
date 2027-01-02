package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Group content in the TRaSH-Guides export: whether each format is
// required, optional or optional and on by default, formats added to a
// group, and whether the group is on by default. A group file is shared by
// every profile it includes, so a change to it changes those profiles too.

// groupContent writes the builder's group settings into the group files.
// Only settings changed by hand in the builder (Edited) are written; any
// other difference is reported and the file left as it is, so a guide
// change made after the profile was saved is not undone.
func (x *trashExporter) groupContent() {
	index := x.indexByTrashID("cf-groups")
	gids := make([]string, 0, len(x.b.Groups))
	for id := range x.b.Groups {
		gids = append(gids, id)
	}
	sort.Strings(gids)
	roleIDs := make([]string, 0, len(x.b.Roles))
	for id := range x.b.Roles {
		roleIDs = append(roleIDs, id)
	}
	sort.Strings(roleIDs)
	for _, gid := range gids {
		gr := x.b.Groups[gid]
		grp := x.groups[gid]
		if !gr.Included || grp == nil {
			continue
		}
		rel := index[gid]
		if rel == "" {
			continue // groupIncludes reports it
		}
		before, err := x.read(rel)
		if err != nil {
			x.issue("error", "Could not read %s.", rel)
			continue
		}
		data := before
		var lines []string
		failed := false
		for _, id := range roleIDs {
			r := x.b.Roles[id]
			if r.Role != BuilderRoleGroup || r.Group != gid {
				continue
			}
			cf := x.ad.CustomFormats[id]
			if cf == nil {
				continue
			}
			var entry *CFGroupEntry
			for i := range grp.CustomFormats {
				if grp.CustomFormats[i].TrashID == id {
					entry = &grp.CustomFormats[i]
				}
			}
			def := !r.Required && r.Default
			if entry == nil {
				if !r.Edited {
					x.issue("warning", "%s is in group %s in the builder, but the group file does not list it. Choose Required or Optional for it in the builder to add it to the group.", cf.Name, grp.Name)
					continue
				}
				_, ids, names, err := groupEntries(data)
				if err != nil {
					x.issue("error", "Could not read the formats in %s: %v", rel, err)
					failed = true
					break
				}
				opts := []TrashPlacementOption{{Key: placeFirst, Label: "At the top"}}
				for i := range ids {
					opts = append(opts, TrashPlacementOption{Key: ids[i], Label: names[i]})
				}
				suggested := placeFirst
				if len(ids) > 0 {
					suggested = ids[len(ids)-1]
				}
				after := x.placement("cf:"+gid+":"+id, rel, cf.Name+" in "+grp.Name, opts, suggested)
				data, err = insertGroupEntry(data, after, cf.Name, id, r.Required, def)
				if err != nil {
					x.issue("error", "Could not add %s to %s: %v", cf.Name, rel, err)
					failed = true
					break
				}
				lines = append(lines, fmt.Sprintf("%s added as %s", cf.Name, groupRoleWord(r.Required, def)))
				continue
			}
			oldDef := !entry.Required && entry.Default != nil && *entry.Default
			if entry.Required == r.Required && oldDef == def {
				continue
			}
			if !r.Edited {
				x.issue("warning", "Group %s now has %s as %s; the builder had %s when the profile was saved. The group file is left as it is. Choose again in the builder to change it.", grp.Name, cf.Name, groupRoleWord(entry.Required, oldDef), groupRoleWord(r.Required, def))
				continue
			}
			data, err = editGroupEntry(data, id, r.Required, def)
			if err != nil {
				x.issue("error", "Could not change %s in %s: %v", cf.Name, rel, err)
				failed = true
				break
			}
			lines = append(lines, fmt.Sprintf("%s %s -> %s", cf.Name, groupRoleWord(entry.Required, oldDef), groupRoleWord(r.Required, def)))
		}
		if failed {
			continue
		}
		if fileOn := grp.Default == "true"; gr.Default != fileOn {
			if gr.Edited {
				data, err = setGroupDefault(data, gr.Default)
				if err != nil {
					x.issue("error", "Could not change %s: %v", rel, err)
					continue
				}
				lines = append(lines, "the group "+onWord(gr.Default)+" by default (was "+onWord(fileOn)+")")
			} else {
				x.issue("warning", "Group %s is now %s by default in the group file; the builder had %s. The group file is left as it is.", grp.Name, onWord(fileOn), onWord(gr.Default))
			}
		}
		if len(lines) == 0 {
			continue
		}
		if pickOneGroup(grp) {
			if on := groupDefaultMembers(data); len(on) > 1 {
				x.issue("error", "Group %s asks for only one of its formats, but %s would each be required or on by default. Make all but one optional.", grp.Name, strings.Join(on, " and "))
			}
		}
		x.addFile(rel, before, data, grp.Name+": "+strings.Join(lines, "; "))
		for _, l := range lines {
			x.change("Group %s: %s.", grp.Name, l)
		}
		var others []string
		for name, pid := range grp.QualityProfiles.Include {
			if pid != x.pid && pid != x.b.UpdateOf {
				others = append(others, name)
			}
		}
		sort.Strings(others)
		if len(others) > 0 {
			x.issue("confirm", "Group %s is shared with %d other guide profiles (%s). These changes to the group change it for them too: %s.", grp.Name, len(others), strings.Join(others, ", "), strings.Join(lines, "; "))
		}
	}
}

func groupRoleWord(required, def bool) string {
	switch {
	case required:
		return "required"
	case def:
		return "optional, on by default"
	default:
		return "optional"
	}
}

// pickOneGroup reports whether a group asks for only one of its formats,
// read from its description the way the catalog marks it exclusive.
func pickOneGroup(grp *TrashCFGroup) bool {
	d := strings.ToLower(grp.TrashDescription)
	return strings.Contains(d, "only score or enable one") || strings.Contains(d, "only enable one")
}

// groupDefaultMembers names the formats in a group file that are required
// or on by default.
func groupDefaultMembers(data []byte) []string {
	elems, _, _, err := groupEntries(data)
	if err != nil {
		return nil
	}
	var out []string
	for _, el := range elems {
		var e CFGroupEntry
		if json.Unmarshal(data[el.Start:el.End], &e) != nil {
			continue
		}
		if e.Required || (e.Default != nil && *e.Default) {
			out = append(out, e.Name)
		}
	}
	return out
}

// placeFirst is the placement key for "at the top of the list".
const placeFirst = "^"

// includeEntries lists a group file's quality_profiles.include in file
// order: profile names and trash_ids.
func includeEntries(data []byte) (names, ids []string) {
	members, _, err := objectMembers(data, 0)
	if err != nil {
		return nil, nil
	}
	qi := findMember(members, "quality_profiles")
	if qi < 0 {
		return nil, nil
	}
	qm, _, err := objectMembers(data, members[qi].ValStart)
	if err != nil {
		return nil, nil
	}
	ii := findMember(qm, "include")
	if ii < 0 {
		return nil, nil
	}
	entries, _, err := objectMembers(data, qm[ii].ValStart)
	if err != nil {
		return nil, nil
	}
	for _, e := range entries {
		var v string
		_ = json.Unmarshal(data[e.ValStart:e.ValEnd], &v)
		names = append(names, e.Key)
		ids = append(ids, v)
	}
	return names, ids
}

// groupEntries returns the elements of a group file's custom_formats with
// the trash_id and name of each.
func groupEntries(data []byte) (elems []jsonElem, ids, names []string, err error) {
	members, _, err := objectMembers(data, 0)
	if err != nil {
		return nil, nil, nil, err
	}
	ci := findMember(members, "custom_formats")
	if ci < 0 {
		return nil, nil, nil, fmt.Errorf("no custom_formats")
	}
	elems, _, err = arrayElems(data, members[ci].ValStart)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, el := range elems {
		var e struct {
			Name    string `json:"name"`
			TrashID string `json:"trash_id"`
		}
		_ = json.Unmarshal(data[el.Start:el.End], &e)
		ids = append(ids, e.TrashID)
		names = append(names, e.Name)
	}
	return elems, ids, names, nil
}

// groupEntryObject finds the custom_formats entry for id and returns its
// members and its end offset.
func groupEntryObject(data []byte, id string) (jsonElem, []jsonMember, int, error) {
	elems, ids, _, err := groupEntries(data)
	if err != nil {
		return jsonElem{}, nil, 0, err
	}
	for i := range ids {
		if ids[i] == id {
			om, end, err := objectMembers(data, elems[i].Start)
			return elems[i], om, end, err
		}
	}
	return jsonElem{}, nil, 0, fmt.Errorf("the group does not list %s", id)
}

// editGroupEntry sets required on the custom_formats entry for id and
// writes "default": true when def, or takes "default" out when not.
func editGroupEntry(data []byte, id string, required, def bool) ([]byte, error) {
	_, om, _, err := groupEntryObject(data, id)
	if err != nil {
		return nil, err
	}
	out := data
	if ri := findMember(om, "required"); ri >= 0 {
		out = setMemberValue(out, om[ri], guideValue(required))
	} else {
		at := findMember(om, "trash_id")
		if at < 0 {
			at = len(om) - 1
		}
		out = insertMember(out, om, at, "required", guideValue(required))
	}
	el, om, end, err := groupEntryObject(out, id)
	if err != nil {
		return nil, err
	}
	di := findMember(om, "default")
	switch {
	case def && di >= 0:
		out = setMemberValue(out, om[di], []byte("true"))
	case def:
		out = insertMember(out, om, len(om)-1, "default", []byte("true"))
	case di >= 0:
		out = removeMember(out, om, di, el.Start, end)
	}
	return out, nil
}

// insertGroupEntry adds a format to a group file's custom_formats after
// the entry with trash_id after (placeFirst puts it first, an unknown id
// last), written like its neighbours.
func insertGroupEntry(data []byte, after, name, id string, required, def bool) ([]byte, error) {
	elems, ids, _, err := groupEntries(data)
	if err != nil {
		return nil, err
	}
	keys := []string{"name", "trash_id", "required"}
	vals := [][]byte{guideString(name), guideString(id), guideValue(required)}
	if def {
		keys = append(keys, "default")
		vals = append(vals, []byte("true"))
	}
	if len(elems) == 0 {
		members, _, err := objectMembers(data, 0)
		if err != nil {
			return nil, err
		}
		m := members[findMember(members, "custom_formats")]
		ind := lineIndent(data, m.KeyStart)
		obj := writeObjectMembers(keys, vals, ind+"  ")
		return setMemberValue(data, m, writeArrayElements([][]byte{obj}, ind)), nil
	}
	// Indent of the entries and of their members, from the first entry.
	ind := lineIndent(data, elems[0].Start)
	inner := ind + "  "
	if om, _, err := objectMembers(data, elems[0].Start); err == nil && len(om) > 0 {
		if in := lineIndent(data, om[0].KeyStart); len(in) > len(ind) {
			inner = in
		}
	}
	var obj bytes.Buffer
	obj.WriteString("{\n")
	for i := range keys {
		obj.WriteString(inner)
		obj.Write(guideString(keys[i]))
		obj.WriteString(": ")
		obj.Write(vals[i])
		if i < len(keys)-1 {
			obj.WriteByte(',')
		}
		obj.WriteByte('\n')
	}
	obj.WriteString(ind + "}")
	at := len(elems) - 1
	if after == placeFirst {
		at = -1
	} else {
		for i := range ids {
			if ids[i] == after {
				at = i
			}
		}
	}
	if at < 0 {
		return splice(data, elems[0].Start, elems[0].Start, append(obj.Bytes(), []byte(",\n"+ind)...)), nil
	}
	return splice(data, elems[at].End, elems[at].End, append([]byte(",\n"+ind), obj.Bytes()...)), nil
}

// setGroupDefault writes "default": "true" at the top of a group file, or
// takes it out. The guide leaves the key out for groups that are off.
func setGroupDefault(data []byte, on bool) ([]byte, error) {
	members, end, err := objectMembers(data, 0)
	if err != nil {
		return nil, err
	}
	di := findMember(members, "default")
	switch {
	case on && di >= 0:
		return setMemberValue(data, members[di], guideString("true")), nil
	case on:
		at := findMember(members, "trash_description")
		if at < 0 {
			at = findMember(members, "trash_id")
		}
		return insertMember(data, members, at, "default", guideString("true")), nil
	case di >= 0:
		return removeMember(data, members, di, 0, end), nil
	}
	return data, nil
}
