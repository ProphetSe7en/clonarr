package arr

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// What a rename run sends to Radarr and Sonarr. Every call here changes
// something in the Arr or on disk, so none is ever retried: a failed call is
// reported and the run stops.

// ErrNotFound is returned when the Arr answers 404 for an item, which means
// it was deleted.
var ErrNotFound = errors.New("not found in the Arr")

// ErrRefused is wrapped by the error of a change the Arr turned down with a
// 4xx status: it did nothing. After any other error it may have done it.
var ErrRefused = errors.New("refused by the Arr")

// refusedError reads as its message alone.
type refusedError struct{ msg string }

func (e refusedError) Error() string { return e.msg }
func (e refusedError) Unwrap() error { return ErrRefused }

// itemsPath is the API name for an app's items: "movie" or "series".
func itemsPath(appType string) string {
	if appType == "sonarr" {
		return "series"
	}
	return "movie"
}

// sendJSON sends a request that changes something and decodes the answer
// into out (when not nil). Any status outside 2xx is an error.
func (c *ArrClient) sendJSON(method, path, what string, body, out any) error {
	data, status, err := c.DoRequest(method, path, body)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if status == 404 {
		return fmt.Errorf("%s: %w", what, ErrNotFound)
	}
	if status < 200 || status >= 300 {
		err := fmt.Errorf("%s: HTTP %d: %s", what, status, truncate(string(data), 200))
		if status >= 400 && status < 500 && status != 408 {
			return refusedError{err.Error()}
		}
		return err
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("parse %s: %w", what, err)
	}
	return nil
}

// ItemFolder returns the folder of one movie or series and the root folder
// the Arr has it under. A deleted item gives ErrNotFound.
func (c *ArrClient) ItemFolder(appType string, id int) (path, root string, err error) {
	var out struct {
		Path           string `json:"path"`
		RootFolderPath string `json:"rootFolderPath"`
	}
	what := itemsPath(appType)
	data, status, err := c.DoRequest("GET", "/"+what+"/"+strconv.Itoa(id), nil)
	if err != nil {
		return "", "", err
	}
	if status == 404 {
		return "", "", ErrNotFound
	}
	if status != 200 {
		return "", "", fmt.Errorf("%s: HTTP %d: %s", what, status, truncate(string(data), 200))
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", "", fmt.Errorf("parse %s: %w", what, err)
	}
	return out.Path, out.RootFolderPath, nil
}

// TrackedFiles returns the files the Arr has on record for one item, as
// file id -> path relative to the item's folder.
func (c *ArrClient) TrackedFiles(appType string, id int) (map[int]string, error) {
	out := map[int]string{}
	if appType == "sonarr" {
		files, err := c.ListEpisodeFiles(id)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			out[f.ID] = f.RelativePath
		}
		return out, nil
	}
	files, err := c.ListMovieFiles([]int{id})
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		out[f.ID] = f.RelativePath
	}
	return out, nil
}

// MediaFilesOnDisk returns the video files under dir as the Arr sees them on
// disk, relative to dir.
func (c *ArrClient) MediaFilesOnDisk(dir string) ([]string, error) {
	var files []struct {
		RelativePath string `json:"relativePath"`
	}
	// One folder per call: the size limit of a list, but the shared timeout.
	if err := c.getJSONOn(c.client, "/filesystem/mediafiles?path="+url.QueryEscape(dir), "media files", &files, maxListResponse); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.RelativePath)
	}
	return out, nil
}

// DiskFile is one file under a folder, as the Arr sees its disk.
type DiskFile struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified string `json:"lastModified"`
}

// FilesUnder lists every file under dir, going at most depth folders down,
// and stops with an error past limit files.
func (c *ArrClient) FilesUnder(dir string, depth, limit int) ([]DiskFile, error) {
	var out []DiskFile
	var walk func(d string, left int) error
	walk = func(d string, left int) error {
		if !strings.HasSuffix(d, "/") && !strings.HasSuffix(d, "\\") {
			d += "/"
		}
		var resp struct {
			Directories []struct {
				Path string `json:"path"`
			} `json:"directories"`
			Files []DiskFile `json:"files"`
		}
		q := url.Values{}
		q.Set("path", d)
		q.Set("includeFiles", "true")
		if err := c.getJSON("/filesystem?"+q.Encode(), "files", &resp); err != nil {
			return err
		}
		out = append(out, resp.Files...)
		if len(out) > limit {
			return fmt.Errorf("more than %d files under %s", limit, dir)
		}
		if left == 0 {
			return nil
		}
		for _, sub := range resp.Directories {
			if err := walk(sub.Path, left-1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(dir, depth); err != nil {
		return nil, err
	}
	return out, nil
}

// ListCommands returns the Arr's queued, running and recent commands.
func (c *ArrClient) ListCommands() ([]ArrCommand, error) {
	var out []ArrCommand
	if err := c.getJSON("/command", "commands", &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RefreshItem asks the Arr to refresh one movie or series (reload its
// information and rescan its files) and returns the queued command.
func (c *ArrClient) RefreshItem(appType string, id int) (*ArrCommand, error) {
	body := map[string]any{"name": "RefreshMovie", "movieIds": []int{id}}
	if appType == "sonarr" {
		body = map[string]any{"name": "RefreshSeries", "seriesIds": []int{id}, "seriesId": id}
	}
	var out ArrCommand
	if err := c.sendJSON("POST", "/command", "refresh", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RenameFiles asks the Arr to rename the given files of one item to the
// names its rename preview gives them, and returns the queued command.
func (c *ArrClient) RenameFiles(appType string, id int, fileIDs []int) (*ArrCommand, error) {
	body := map[string]any{"name": "RenameFiles", "movieId": id, "files": fileIDs}
	if appType == "sonarr" {
		body = map[string]any{"name": "RenameFiles", "seriesId": id, "files": fileIDs}
	}
	var out ArrCommand
	if err := c.sendJSON("POST", "/command", "rename files", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// MoveToRoot "moves" one item to the root folder it is already in, with
// move files on. The Arr then moves its folder to <root>/<folder name from
// the naming format>, which is how its own web page renames a folder. The
// move runs as a command (BulkMoveMovie / BulkMoveSeries) the caller waits
// for.
func (c *ArrClient) MoveToRoot(appType string, id int, root string) error {
	idsField := "movieIds"
	if appType == "sonarr" {
		idsField = "seriesIds"
	}
	body := map[string]any{idsField: []int{id}, "rootFolderPath": root, "moveFiles": true}
	return c.sendJSON("PUT", "/"+itemsPath(appType)+"/editor", "move folder", body, nil)
}

// RefreshCommand and MoveCommand are the names of the commands a rename run
// waits on before and after moving a folder.
func RefreshCommand(appType string) string {
	if appType == "sonarr" {
		return "RefreshSeries"
	}
	return "RefreshMovie"
}

func MoveCommand(appType string) string {
	if appType == "sonarr" {
		return "BulkMoveSeries"
	}
	return "BulkMoveMovie"
}
