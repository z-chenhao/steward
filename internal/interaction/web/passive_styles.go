package web

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var errPassiveStyle = errors.New("invalid passive stylesheet")
var passiveStyleNumber = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?(?:px)?$`)
var passiveStyleCombinator = regexp.MustCompile(`\s*([>+~])\s*`)

// One bounded parser, with feature-owned selector/property/value capabilities.
// Apps, Memory and Trace are its actual consumers; no public CSS API is exposed.
func validatePassiveStylesheet(source string, slots map[string]string, conditionPattern *regexp.Regexp, valueAllowed func(string, string, string) bool) error {
	return validatePassiveStylesheetRules(source, slots, conditionPattern, valueAllowed, 256)
}

// Workbench has 270 original rules; other consumers retain their 256-rule cap.
func validatePassiveStylesheetRules(source string, slots map[string]string, conditionPattern *regexp.Regexp, valueAllowed func(string, string, string) bool, maxRules int) error {
	return walkPassiveStylesheet(source, conditionPattern, maxRules, func(selector, body string) error {
		allowed, ok := slots[selector]
		if !ok {
			return errPassiveStyle
		}
		return walkPassiveDeclarations(body, func(property, value string) error {
			if !strings.Contains(allowed, " "+property+" ") {
				return errPassiveStyle
			}
			if !valueAllowed(selector, property, value) {
				return fmt.Errorf("%w: %s / %s", errPassiveStyle, selector, property)
			}
			return nil
		})
	})
}

func walkPassiveStylesheet(source string, conditionPattern *regexp.Regexp, maxRules int, rule func(selector, body string) error) error {
	if len(source) > 32<<10 {
		return errPassiveStyle
	}
	for {
		at := strings.Index(source, "/*")
		if at < 0 {
			break
		}
		end := strings.Index(source[at+2:], "*/")
		if end < 0 {
			return errPassiveStyle
		}
		source = source[:at] + source[at+2+end+2:]
	}
	if strings.ContainsAny(source, "\\\"'<!") {
		return errPassiveStyle
	}
	rules := 0
	var parse func(string, int) error
	parse = func(text string, depth int) error {
		if depth > 2 {
			return errPassiveStyle
		}
		for text = strings.TrimSpace(text); text != ""; text = strings.TrimSpace(text) {
			opening := strings.IndexByte(text, '{')
			if opening < 1 {
				return errPassiveStyle
			}
			header := strings.TrimSpace(text[:opening])
			level, end := 1, opening+1
			for end < len(text) && level > 0 {
				if text[end] == '{' {
					level++
				}
				if text[end] == '}' {
					level--
				}
				end++
			}
			if level != 0 {
				return errPassiveStyle
			}
			body := text[opening+1 : end-1]
			text = text[end:]
			rules++
			if rules > maxRules {
				return errPassiveStyle
			}
			if strings.HasPrefix(header, "@") {
				condition := conditionPattern.FindStringSubmatch(header)
				if condition == nil {
					return errPassiveStyle
				}
				width, _ := strconv.Atoi(condition[len(condition)-1])
				if width < 1 || width > 4096 {
					return errPassiveStyle
				}
				if err := parse(body, depth+1); err != nil {
					return err
				}
				continue
			}
			selector := passiveStyleCombinator.ReplaceAllString(strings.Join(strings.Fields(header), " "), "$1")
			if err := rule(selector, body); err != nil {
				return err
			}
		}
		return nil
	}
	if err := parse(source, 0); err != nil {
		return err
	}
	if rules == 0 {
		return errPassiveStyle
	}
	return nil
}

func walkPassiveDeclarations(body string, declaration func(property, value string) error) error {
	for _, raw := range strings.Split(body, ";") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		property, value, ok := strings.Cut(raw, ":")
		if !ok {
			return errPassiveStyle
		}
		if err := declaration(strings.TrimSpace(property), strings.TrimSpace(value)); err != nil {
			return err
		}
	}
	return nil
}

// These declarations come from original embedded assets. The selected plugin
// stylesheet still goes through validation against the resulting permissions.
func originalStyleValues(source string, condition *regexp.Regexp, maxRules int) map[string]string {
	values := make(map[string]string)
	err := walkPassiveStylesheet(source, condition, maxRules, func(selector, body string) error {
		return walkPassiveDeclarations(body, func(property, value string) error {
			key := selector + " / " + property
			if previous := values[key]; previous == "" {
				values[key] = value
			} else if !passiveStyleOne(value, previous) {
				values[key] = previous + "|" + value
			}
			return nil
		})
	})
	if err != nil {
		panic("invalid original embedded stylesheet: " + err.Error())
	}
	return values
}

func passiveStyleSlots(values map[string]string) map[string]string {
	bySelector := make(map[string][]string)
	for key := range values {
		selector, property, _ := strings.Cut(key, " / ")
		bySelector[selector] = append(bySelector[selector], property)
	}
	slots := make(map[string]string, len(bySelector))
	for selector, properties := range bySelector {
		slices.Sort(properties)
		slots[selector] = " " + strings.Join(properties, " ") + " "
	}
	return slots
}

func passiveStyleOne(value, choices string) bool {
	return value != "" && !strings.Contains(value, "|") && strings.Contains("|"+choices+"|", "|"+value+"|")
}
func passiveStyleDimension(value string, min, max float64) bool {
	if !passiveStyleNumber.MatchString(value) {
		return false
	}
	if value != "0" && !strings.HasSuffix(value, "px") {
		return false
	}
	n, err := strconv.ParseFloat(strings.TrimSuffix(value, "px"), 64)
	return err == nil && n >= min && n <= max
}
