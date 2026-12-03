package origin

import "strings"

type Policy struct {
	production bool
	allowed    []string
}

func NewPolicy(env string, allowed []string) Policy {
	return Policy{
		production: strings.EqualFold(env, "production"),
		allowed:    append([]string(nil), allowed...),
	}
}

func (p Policy) Allows(origin string) bool {
	if len(p.allowed) == 0 {
		return !p.production
	}
	for _, allowed := range p.allowed {
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
	}
	return false
}

func (p Policy) HeaderValue(origin string) string {
	for _, allowed := range p.allowed {
		if allowed == "*" {
			return "*"
		}
	}
	return origin
}
