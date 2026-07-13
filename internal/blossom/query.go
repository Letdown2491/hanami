package blossom

import "strings"

// Predicate filters blobs the daemon already knows about.
type Predicate func(BlobDescriptor) bool

func matchesCategory(b BlobDescriptor, category string) bool {
	t := strings.ToLower(b.Type)
	switch category {
	case "image":
		return strings.HasPrefix(t, "image/")
	case "audio":
		return strings.HasPrefix(t, "audio/")
	case "video":
		return strings.HasPrefix(t, "video/")
	case "doc", "document":
		return strings.HasPrefix(t, "application/") || strings.HasPrefix(t, "text/")
	default:
		return t == category || strings.HasPrefix(t, category+"/")
	}
}

// ParseQuery compiles a search query into a Predicate, or nil for an empty
// query. Supports plain text (matches sha/type/url), is:image|audio|video|doc,
// type:<substring>, and negation via not:<term> or -<term>. Space-separated
// tokens are AND-ed. Ports src/blossom/search.ts.
func ParseQuery(query string) Predicate {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return nil
	}
	var preds []Predicate
	for _, raw := range tokens {
		token := raw
		negate := false
		switch {
		case strings.HasPrefix(token, "not:"):
			negate = true
			token = token[4:]
		case strings.HasPrefix(token, "-") && len(token) > 1:
			negate = true
			token = token[1:]
		}

		var p Predicate
		switch {
		case strings.HasPrefix(token, "is:"):
			category := token[3:]
			p = func(b BlobDescriptor) bool { return matchesCategory(b, category) }
		case strings.HasPrefix(token, "type:"):
			needle := token[5:]
			p = func(b BlobDescriptor) bool { return strings.Contains(strings.ToLower(b.Type), needle) }
		default:
			needle := token
			p = func(b BlobDescriptor) bool {
				return strings.Contains(b.SHA256, needle) ||
					strings.Contains(strings.ToLower(b.Type), needle) ||
					strings.Contains(strings.ToLower(b.URL), needle)
			}
		}
		if negate {
			inner := p
			p = func(b BlobDescriptor) bool { return !inner(b) }
		}
		preds = append(preds, p)
	}
	return func(b BlobDescriptor) bool {
		for _, p := range preds {
			if !p(b) {
				return false
			}
		}
		return true
	}
}
