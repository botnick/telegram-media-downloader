package app

// newChatDefaults reads the dashboard's "Defaults for new chats" setting
// (config.newChatDefaults). They are applied only when a chat is first added
// to the config; chats that already exist are never rewritten.
//
//	"newChatDefaults": {"filters": {"photos": true, ...}, "archiveMessages": false}
func newChatDefaults(cfg map[string]any) (filters map[string]any, archive bool) {
	filters = normalizedGroupFilters(newGroupFilters())
	d, _ := cfg["newChatDefaults"].(map[string]any)
	if f, ok := d["filters"].(map[string]any); ok {
		for key, value := range f {
			if v, ok := value.(bool); ok {
				if _, known := filters[key]; known {
					filters[key] = v
				}
			}
		}
	}
	archive, _ = d["archiveMessages"].(bool)
	return filters, archive
}

// applyNewChatDefaults gives a chat that is being added for the first time
// the configured default media filters and message archiving.
func applyNewChatDefaults(cfg, group map[string]any) {
	filters, archive := newChatDefaults(cfg)
	group["filters"] = filters
	if archive {
		group["archiveMessages"] = true
	}
}
