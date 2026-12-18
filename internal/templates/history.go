package templates

// Upload is one accepted theme upload kept for the history tooltip.
// The stylesheet is not stored. ID is the template id. Op is add when that
// id is stored for the first time, and update when the same id is stored again.
type Upload struct {
	ID string `json:"id"`
	At int64  `json:"at"`
	Op string `json:"op"`
}

// ValidTemplateID reports whether id can be stored as a theme id.
// light and dark are included with the client and are not uploads.
func ValidTemplateID(id string) bool {
	if id == "" || id == "light" || id == "dark" || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}

// ValidUploadOp reports whether op is one of the two history words.
func ValidUploadOp(op string) bool {
	return op == "add" || op == "update"
}
