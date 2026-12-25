package main

import (
	"bytes"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"strconv"
	"strings"
)

func labelTextLines(path string) []string {
	return strings.Split(strings.TrimSuffix(string(readFile(path)), "\n"), "\n")
}

func labelNames(tracks []object, field string) []string {
	names := make([]string, len(tracks))
	for i, track := range tracks {
		names[i] = str(track[field])
	}
	return names
}

func labelIndices(items []object) []int {
	indices := make([]int, len(items))
	for i, item := range items {
		indices[i] = integer(item["index"])
	}
	return indices
}

func checkLabels(s suite, legacy, folder string) {
	original := s.manifest([]object{{"input": legacy, "include_labels": true}})[0]
	require(equal(original["label_tracks"], []object{}) && integer(original["label_count"]) == 0, original)

	markerInput := filepath.Join(folder, "markers-source.txt")
	writeFile(markerInput, []byte("0.12345678901234567\t0.12345678901234567\t声 — café\n0.2\t0.24\tregion\n\\\t100\t500\n"))
	project := filepath.Join(folder, "markers.aup4")
	exported := filepath.Join(folder, "markers.txt")
	job := object{
		"input": legacy, "output_project": project, "output_labels": exported,
		"export_label_track": 1, "include_labels": true,
		"label_edits": []object{
			{"operation": "create_track", "name": "Markers"},
			{"operation": "create_track", "name": "Markers"},
			{"operation": "create_track", "name": "Empty"},
			{"operation": "add_label", "track": 0, "start_seconds": 0.01, "end_seconds": 0.01, "text": "duplicate"},
			{"operation": "add_label", "track": 0, "start_seconds": 0.01, "end_seconds": 0.01, "text": "duplicate"},
			{"operation": "update_label", "track": 0, "label_index": 0, "start_seconds": 0.08, "end_seconds": 0.1, "text": "updated"},
			{"operation": "import_labels", "track": 1, "input": markerInput},
		},
	}
	dry := s.projectRequest(object{"dry_run": true, "jobs": []object{job}}, 0)
	require(str(dry["status"]) == "succeeded" && !exists(project) && !exists(exported), dry)
	saved := s.mcp(object{"jobs": []object{job}})[0]
	require(num(saved["label_count"]) == 4 && str(obj(saved["published"])["labels"]) == exported, saved)
	loaded := s.mcp(object{"inputs": []string{project}, "include_labels": true}, mcpTool("audacity_inspect_projects"))[0]
	tracks := objects(loaded["label_tracks"])
	require(equal(labelNames(tracks, "name"), []string{"Markers", "Markers", "Empty"}), tracks)
	require(equal(labelIndices(tracks), []int{0, 1, 2}), tracks)
	firstLabels := objects(tracks[0]["labels"])
	require(equal(labelNames(firstLabels, "text"), []string{"duplicate", "updated"}), tracks)
	require(equal(labelIndices(firstLabels), []int{0, 1}), tracks)
	imported := objects(tracks[1]["labels"])
	require(len(imported) == 2, imported)
	point, spectral := imported[0], imported[1]
	const precise = 0.12345678901234567
	require(near(num(point["start_seconds"]), precise, 1e-12), point)
	require(num(point["start_seconds"]) == num(point["end_seconds"]) && str(point["text"]) == "声 — café", point)
	require(num(spectral["low_hz"]) == 100 && num(spectral["high_hz"]) == 500, spectral)
	lines := labelTextLines(exported)
	require(len(lines) == 3 && strings.HasSuffix(lines[0], "\t声 — café") && lines[2] == "\\\t100\t500", lines)
	exportedTime, err := strconv.ParseFloat(strings.Split(lines[0], "\t")[0], 64)
	require(err == nil, err)
	require(math.Abs(exportedTime-precise) <= 1e-15, lines)

	newProject := filepath.Join(folder, "markers-reimported.aup4")
	emptyExport := filepath.Join(folder, "markers-empty.txt")
	edited := s.manifest([]object{{
		"input": project, "output_project": newProject, "output_labels": emptyExport,
		"export_label_track": 1, "include_labels": true,
		"label_edits": []object{
			{"operation": "delete_label", "track": 0, "label_index": 0},
			{"operation": "delete_track", "track": 1},
			{"operation": "rename_track", "track": 0, "name": "One label"},
			{"operation": "create_track", "name": "Imported"},
			{"operation": "import_labels", "track": 2, "input": exported},
		},
	}})[0]
	require(len(readFile(emptyExport)) == 0, edited)
	reloaded := s.manifest([]object{{"input": newProject, "include_labels": true}})[0]
	reloadedTracks := objects(reloaded["label_tracks"])
	require(num(reloaded["label_count"]) == 3, reloaded)
	require(equal(labelNames(reloadedTracks, "name"), []string{"One label", "Empty", "Imported"}), reloaded)
	require(equal(reloadedTracks[2]["labels"], imported), reloaded)

	tooMany := filepath.Join(folder, "many-markers.txt")
	var manyMarkers strings.Builder
	for index := 0; index < 300; index++ {
		time := float64(index) / 1000
		fmt.Fprintf(&manyMarkers, "%g\t%g\t%d\n", time, time, index)
	}
	writeFile(tooMany, []byte(manyMarkers.String()))
	allLabels := filepath.Join(folder, "all-markers.txt")
	bounded := s.manifest([]object{{
		"input": legacy, "include_labels": true, "output_labels": allLabels,
		"label_edits": []object{
			{"operation": "create_track", "name": "Many"},
			{"operation": "import_labels", "track": 0, "input": tooMany},
		},
	}})[0]
	track := objects(bounded["label_tracks"])[0]
	require(num(track["label_count"]) == 300 && track["labels_truncated"] == true && len(array(track["labels"])) <= 256, bounded)
	require(len(labelTextLines(allLabels)) == 300, allLabels)

	checkLabelPages(s, legacy, folder)

	failedPath := filepath.Join(folder, "markers-invalid.aup4")
	invalidEdits := []struct {
		edit object
		code string
	}{
		{object{"operation": "add_label", "track": 0, "start_seconds": 1, "end_seconds": 0, "text": "bad"}, "invalid_job"},
		{object{"operation": "delete_label", "track": 0, "label_index": 99}, "label_not_found"},
		{object{"operation": "delete_track", "track": 99}, "label_track_not_found"},
	}
	for _, invalid := range invalidEdits {
		failure := s.manifest([]object{{"input": project, "output_project": failedPath, "label_edits": []object{invalid.edit}}}, 1)[0]
		require(str(failure["error_code"]) == invalid.code && !exists(failedPath), failure)
		if invalid.code != "invalid_job" {
			require(num(failure["label_edit_index"]) == 0, failure)
		}
	}
	existing := readFile(exported)
	blocked := s.manifest([]object{{"input": project, "output_labels": exported}}, 1)[0]
	require(str(blocked["error_code"]) == "output_exists" && bytes.Equal(readFile(exported), existing), blocked)
}

func checkLabelPages(s suite, legacy, folder string) {
	long := strings.Repeat("x", 6000)
	tracks := []struct {
		name   string
		labels []string
	}{
		{"Long markers", []string{long, long, long, long}},
		{"Short markers", make([]string, 300)},
		{"Oversized marker", []string{strings.Repeat("\"", 8192), "next"}},
	}
	var edits []object
	for index, track := range tracks {
		labelFile := filepath.Join(folder, fmt.Sprintf("pagination-%d.txt", index))
		var contents strings.Builder
		for i, text := range track.labels {
			fmt.Fprintf(&contents, "%d\t%d\t%s\n", i, i, text)
		}
		writeFile(labelFile, []byte(contents.String()))
		edits = append(edits, object{"operation": "create_track", "name": track.name},
			object{"operation": "import_labels", "track": index, "input": labelFile})
	}
	project := filepath.Join(folder, "label-pages.aup4")
	s.manifest([]object{{"input": legacy, "output_project": project, "label_edits": edits}})
	sourceHash := digest(project)
	cli := func(fields object, status ...int) object {
		request := object{"input": project, "include_labels": true}
		maps.Copy(request, fields)
		return s.manifest([]object{request}, status...)[0]
	}
	mcp := func(fields object) object {
		request := object{"inputs": []string{project}, "include_labels": true}
		maps.Copy(request, fields)
		return s.mcp(request, mcpTool("audacity_inspect_projects"))[0]
	}
	checkPage := func(reply object, index, start, end int) object {
		require(integer(reply["label_count"]) == 306 && reply["label_tracks_truncated"] != true, reply)
		pages := objects(reply["label_tracks"])
		require(len(pages) == 1, reply)
		page := pages[0]
		require(integer(page["index"]) == index && page["name"] == tracks[index].name &&
			integer(page["label_count"]) == len(tracks[index].labels), page)
		indices := labelIndices(objects(page["labels"]))
		require(len(indices) == end-start, page)
		for i, labelIndex := range indices {
			require(labelIndex == start+i, page)
		}
		require(len(jsonText(reply["label_tracks"])) <= 16*1024, "label payload exceeds its byte budget")
		return page
	}
	checkLast := func(page object) {
		_, next := page["next_label_offset"]
		require(!next && page["labels_truncated"] != true, page)
	}

	// Continue the overview's byte-limited first track using a read-only CLI job.
	overview := objects(cli(nil)["label_tracks"])[0]
	require(overview["labels_truncated"] == true && integer(overview["next_label_offset"]) == 2, overview)
	page := checkPage(cli(object{"label_track": 0, "label_offset": overview["next_label_offset"]}), 0, 2, 4)
	require(equal(labelNames(objects(page["labels"]), "text"), tracks[0].labels[2:]), page)
	checkLast(page)

	// The second track gets a fresh record budget in MCP without file output.
	page = checkPage(mcp(object{"label_track": 1}), 1, 0, 256)
	require(page["labels_truncated"] == true && integer(page["next_label_offset"]) == 256, page)
	page = checkPage(mcp(object{"label_track": 1, "label_offset": page["next_label_offset"]}), 1, 256, 300)
	checkLast(page)
	page = checkPage(cli(object{"label_track": 1, "label_offset": 270, "label_limit": 3}), 1, 270, 273)
	require(page["labels_truncated"] == true && integer(page["next_label_offset"]) == 273, page)
	checkLast(checkPage(cli(object{"label_track": 1, "label_offset": 300}), 1, 300, 300))

	page = checkPage(cli(object{"label_track": 2, "label_limit": 1}), 2, 0, 1)
	require(objects(page["labels"])[0]["text_omitted"] == true && integer(page["next_label_offset"]) == 1, page)
	page = checkPage(cli(object{"label_track": 2, "label_offset": page["next_label_offset"]}), 2, 1, 2)
	_, next := page["next_label_offset"]
	require(objects(page["labels"])[0]["text"] == "next" && !next, page)

	failure := cli(object{"label_track": 3}, 1)
	_, editIndex := failure["label_edit_index"]
	require(failure["error_code"] == "label_track_not_found" && !editIndex, failure)
	require(digest(project) == sourceHash, project)
}
