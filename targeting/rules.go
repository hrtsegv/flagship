// Package targeting defines the ordered rules shared by the control plane and SDK.
package targeting

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// Rule supplies a boolean result when a string attribute equals a literal.
type Rule struct {
	Attribute string `json:"attribute"`
	Equals    string `json:"equals"`
	Enabled   bool   `json:"enabled"`
}

// Rules holds an immutable sequence. Its zero value contains no rules.
// Copies can safely share the private sequence across snapshots and events.
type Rules struct {
	ordered *[]Rule
}

// NewRules copies rules in evaluation order.
func NewRules(rules ...Rule) (Rules, error) {
	return validatedRules(slices.Clone(rules))
}

func validatedRules(ordered []Rule) (Rules, error) {
	if len(ordered) == 0 {
		return Rules{}, nil
	}
	for _, rule := range ordered {
		if strings.TrimSpace(rule.Attribute) == "" {
			return Rules{}, errors.New("targeting rule requires a nonblank attribute")
		}
		if !utf8.ValidString(rule.Attribute) || !utf8.ValidString(rule.Equals) ||
			strings.ContainsRune(rule.Attribute, 0) || strings.ContainsRune(rule.Equals, 0) {
			return Rules{}, errors.New("rule strings must be UTF-8 without NUL")
		}
	}
	return Rules{ordered: &ordered}, nil
}

// Evaluate returns the first matching rule's result or the configured default.
func (rules Rules) Evaluate(attributes map[string]string, enabled bool) bool {
	if result, ok := rules.Match(attributes); ok {
		return result
	}
	return enabled
}

// Match returns the first matching result and whether any rule matched.
func (rules Rules) Match(attributes map[string]string) (bool, bool) {
	if rules.ordered != nil && len(attributes) != 0 {
		for _, rule := range *rules.ordered {
			if value, present := attributes[rule.Attribute]; present && value == rule.Equals {
				return rule.Enabled, true
			}
		}
	}
	return false, false
}

func (rules Rules) MarshalJSON() ([]byte, error) {
	if rules.ordered == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(*rules.ordered)
}

func (rules *Rules) UnmarshalJSON(data []byte) error {
	var entries []struct {
		Attribute string  `json:"attribute"`
		Equals    *string `json:"equals"`
		Enabled   *bool   `json:"enabled"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&entries); err != nil {
		return err
	}
	if entries == nil {
		return errors.New("rules must be an array")
	}
	ordered := make([]Rule, 0, len(entries))
	for _, entry := range entries {
		if entry.Equals == nil || entry.Enabled == nil {
			return errors.New("each targeting rule requires attribute, equals, and enabled")
		}
		ordered = append(ordered, Rule{Attribute: entry.Attribute, Equals: *entry.Equals, Enabled: *entry.Enabled})
	}
	next, err := validatedRules(ordered)
	if err != nil {
		return err
	}
	*rules = next
	return nil
}
