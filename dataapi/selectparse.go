package dataapi

import (
	"fmt"
	"strings"
)

// selectItem is one entry of a select list: a column ("name", "alias:name", "*"), or an embedded table
// ("rel(...)", "alias:rel!inner(...)", "rel!fkey_name(...)").
type selectItem struct {
	alias    string
	name     string
	isStar   bool
	isEmbed  bool
	isInner  bool
	hint     string
	children []selectItem
}

// key is the name the item has in the answer.
func (item selectItem) key() string {
	if item.alias != "" {
		return item.alias
	}

	return item.name
}

func parseSelect(source string) ([]selectItem, error) {
	items, rest, err := parseSelectList(strings.TrimSpace(source))
	if err != nil {
		return nil, err
	}
	if rest != "" {
		return nil, fmt.Errorf("unexpected %q in select", rest)
	}
	if len(items) == 0 {
		return []selectItem{{name: "*", isStar: true}}, nil
	}

	return items, nil
}

// parseSelectList reads items up to the end of source or a closing parenthesis, which it leaves in the rest.
func parseSelectList(source string) ([]selectItem, string, error) {
	var items []selectItem
	for {
		source = strings.TrimSpace(source)
		if source == "" || source[0] == ')' {
			return items, source, nil
		}

		item, rest, err := parseSelectItem(source)
		if err != nil {
			return nil, "", err
		}
		items = append(items, item)

		rest = strings.TrimSpace(rest)
		if strings.HasPrefix(rest, ",") {
			source = rest[1:]
			continue
		}

		return items, rest, nil
	}
}

func parseSelectItem(source string) (selectItem, string, error) {
	end := strings.IndexAny(source, ",()")
	if end == -1 {
		end = len(source)
	}
	head := strings.TrimSpace(source[:end])
	rest := source[end:]

	var item selectItem
	if alias, name, hasAlias := strings.Cut(head, ":"); hasAlias {
		item.alias, head = strings.TrimSpace(alias), strings.TrimSpace(name)
	}
	if name, hint, hasHint := strings.Cut(head, "!"); hasHint {
		head = name
		if hint == "inner" {
			item.isInner = true
		} else if fkey, isInner := strings.CutSuffix(hint, "!inner"); isInner {
			item.hint, item.isInner = fkey, true
		} else {
			item.hint = hint
		}
	}
	item.name = head
	item.isStar = head == "*"

	if !item.isStar && !isIdentifier(item.name) || item.alias != "" && !isIdentifier(item.alias) ||
		item.hint != "" && !isIdentifier(item.hint) {
		return selectItem{}, "", fmt.Errorf("invalid select item %q", head)
	}

	if strings.HasPrefix(rest, "(") {
		children, afterChildren, err := parseSelectList(rest[1:])
		if err != nil {
			return selectItem{}, "", err
		}
		if !strings.HasPrefix(afterChildren, ")") {
			return selectItem{}, "", fmt.Errorf("unclosed embedding of %q", item.name)
		}
		item.isEmbed = true
		item.children = children
		if len(item.children) == 0 {
			item.children = []selectItem{{name: "*", isStar: true}}
		}
		rest = afterChildren[1:]
	}

	return item, rest, nil
}

func isIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for index, character := range value {
		isLetter := character == '_' || character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z'
		isDigit := character >= '0' && character <= '9'
		if !isLetter && !(isDigit && index > 0) {
			return false
		}
	}

	return true
}

func quoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}
