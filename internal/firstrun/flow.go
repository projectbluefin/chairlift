package firstrun

import "github.com/projectbluefin/chairlift/internal/navigation"

// Pages snapshots only visible primary destinations, in the explicit setup
// order. Hardware comes first when present on ASUS laptops and Framework
// computers; unsupported hosts omit it automatically.
func Pages(visible []navigation.Item) []string {
	var pages []string
	for _, name := range []string{"hardware", "livery", "features", "applications", "agents"} {
		for _, item := range visible {
			if item.Name == name {
				pages = append(pages, name)
				break
			}
		}
	}
	return pages
}
