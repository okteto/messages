// Package catalog has the types of message that the application can send.
package catalog

// Type is a type of message and what an account pays to send it.
type Type struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Cost int64  `json:"cost"`
}

// Types lists every type of message, from the cheapest to the most expensive.
var Types = []Type{
	{ID: "text", Name: "Text", Cost: 1},
	{ID: "photo", Name: "Photo", Cost: 5},
	{ID: "video", Name: "Video", Cost: 20},
}

// Find returns the type with the given id.
func Find(id string) (Type, bool) {
	for _, t := range Types {
		if t.ID == id {
			return t, true
		}
	}
	return Type{}, false
}
