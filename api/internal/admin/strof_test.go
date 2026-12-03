package admin

// strOf reads an optional JSON string (the user object's email, REQ-DB-058): "" for null.
func strOf(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
