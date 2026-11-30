package setup

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// SetAttr sets attribute attr on the first <elem> start tag in an XML
// document, editing the text in place so comments and layout survive.
// Comments that merely mention <elem> are skipped (it uses a real parser to
// find the tag). It returns false if there is no such element.
func SetAttr(raw []byte, elem, attr, value string) ([]byte, bool, error) {
	start, end, err := findStartTag(raw, elem)
	if err != nil || start < 0 {
		return raw, false, err
	}
	tag := string(raw[start:end])
	escaped := xmlEscape(value)
	re := regexp.MustCompile(`(\s` + regexp.QuoteMeta(attr) + `\s*=\s*)("[^"]*"|'[^']*')`)
	var newTag string
	if re.MatchString(tag) {
		loc := re.FindStringSubmatchIndex(tag)
		newTag = tag[:loc[2]] + tag[loc[2]:loc[3]] + `"` + escaped + `"` + tag[loc[5]:]
	} else {
		close := strings.LastIndex(tag, ">")
		if strings.HasSuffix(strings.TrimSpace(tag[:close]), "/") {
			close = strings.LastIndex(tag[:close], "/")
		}
		body := strings.TrimRight(tag[:close], " \t")
		newTag = body + " " + attr + `="` + escaped + `"` + tag[len(strings.TrimRight(tag[:close], " \t")):]
		if strings.HasSuffix(newTag, `"/>`) {
			newTag = strings.TrimSuffix(newTag, `/>`) + "/>"
		}
	}
	out := append(append(append([]byte(nil), raw[:start]...), newTag...), raw[end:]...)
	return out, true, nil
}

// SetOrInsert sets an attribute, or - when the element doesn't exist -
// inserts `<elem attr="value"/>` just before the closing tag of the root.
func SetOrInsert(raw []byte, root, elem, attr, value string) ([]byte, error) {
	out, ok, err := SetAttr(raw, elem, attr, value)
	if err != nil || ok {
		return out, err
	}
	closeTag := "</" + root + ">"
	i := bytes.LastIndex(raw, []byte(closeTag))
	if i < 0 {
		return raw, fmt.Errorf("no %s in the file", closeTag)
	}
	line := fmt.Sprintf("  <%s %s=\"%s\"/>\n", elem, attr, xmlEscape(value))
	ls := bytes.LastIndexByte(raw[:i], '\n') + 1
	if len(bytes.TrimSpace(raw[ls:i])) != 0 {
		ls = i
		line = "\n" + line
	}
	return append(append(append([]byte(nil), raw[:ls]...), line...), raw[ls:]...), nil
}

// GetAttr reads an attribute of the first <elem>.
func GetAttr(raw []byte, elem, attr string) string {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if t, ok := tok.(xml.StartElement); ok && t.Name.Local == elem {
			for _, a := range t.Attr {
				if a.Name.Local == attr {
					return a.Value
				}
			}
			return ""
		}
	}
}

func findStartTag(raw []byte, elem string) (int, int, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	for {
		off := int(dec.InputOffset())
		tok, err := dec.Token()
		if err == io.EOF {
			return -1, -1, nil
		}
		if err != nil {
			return -1, -1, err
		}
		if t, ok := tok.(xml.StartElement); ok && t.Name.Local == elem {
			return off, int(dec.InputOffset()), nil
		}
	}
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

func xmlEscape(s string) string { return escaper.Replace(s) }
