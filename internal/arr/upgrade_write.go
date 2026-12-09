package arr

// upgrade_write.go: what an Upgrade Search run sends to Radarr and Sonarr:
// make a tag, add or take a tag off items, and start searches. As with the
// rename calls, none is retried.

// CreateTag makes a tag and returns it. The label must be lowercase letters,
// digits and "-", or the Arr refuses it.
func (c *ArrClient) CreateTag(label string) (*ArrTag, error) {
	var out ArrTag
	if err := c.sendJSON("POST", "/tag", "create tag", map[string]any{"label": label}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EditTag adds (add true) or takes off a tag on the given movies or series,
// through the bulk editor. Other tags on the items are left as they are.
func (c *ArrClient) EditTag(appType string, ids []int, tagID int, add bool) error {
	if len(ids) == 0 {
		return nil
	}
	idsField := "movieIds"
	if appType == "sonarr" {
		idsField = "seriesIds"
	}
	how := "remove"
	if add {
		how = "add"
	}
	body := map[string]any{idsField: ids, "tags": []int{tagID}, "applyTags": how}
	return c.sendJSON("PUT", "/"+itemsPath(appType)+"/editor", "edit tags", body, nil)
}

// SearchCommand is one search to send: Name plus its own fields.
type SearchCommand map[string]any

// MovieSearch, SeriesSearch, SeasonSearch and EpisodeSearch are the search
// commands, in the shapes the Arr's own buttons send.
func MovieSearch(movieID int) SearchCommand {
	return SearchCommand{"name": "MoviesSearch", "movieIds": []int{movieID}}
}

func SeriesSearch(seriesID int) SearchCommand {
	return SearchCommand{"name": "SeriesSearch", "seriesId": seriesID}
}

func SeasonSearch(seriesID, season int) SearchCommand {
	return SearchCommand{"name": "SeasonSearch", "seriesId": seriesID, "seasonNumber": season}
}

func EpisodeSearch(episodeIDs []int) SearchCommand {
	return SearchCommand{"name": "EpisodeSearch", "episodeIds": episodeIDs}
}

// StartSearch queues one search and returns the command.
func (c *ArrClient) StartSearch(cmd SearchCommand) (*ArrCommand, error) {
	var out ArrCommand
	if err := c.sendJSON("POST", "/command", "start search", cmd, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
