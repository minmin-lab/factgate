package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func human(bytes int64) string {
	switch {
	case bytes <= 0:
		return "-"
	case bytes >= 1<<30:
		return fmt.Sprintf("%.2f GiB", float64(bytes)/(1<<30))
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))
	default:
		return fmt.Sprintf("%.1f KiB", float64(bytes)/(1<<10))
	}
}

// printTable prints one Markdown row per record in directory.
func printTable(directory string) error {
	paths, err := filepath.Glob(filepath.Join(directory, "*.json"))
	if err != nil {
		return err
	}
	sort.Strings(paths)
	fmt.Println("| arm | caps | rows | blocks | build s | bundle | HOT | compiler peak RSS | gw start s | dictionary resident | gw RSS load | gw RSS after | first ms (q1/q2/q3) | replay p50 ms (q1/q2/q3) | release | dependency | outcome | dep = SQL | outcome |")
	fmt.Println("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var rec record
		if err := json.Unmarshal(raw, &rec); err != nil || rec.Schema != recordSchema {
			continue
		}
		caps := "default"
		if rec.CapsLifted {
			caps = "lifted"
		}
		build, peak := "-", "-"
		if phase := rec.Phases["compile"]; phase != nil {
			build, peak = fmt.Sprintf("%.1f", phase.Seconds), human(phase.PeakRSSBytes)
		}
		var first, replay []string
		matches := len(rec.Queries) > 0
		for _, query := range rec.Queries {
			first = append(first, fmt.Sprintf("%.0f", query.FirstMS))
			if query.Replay != nil {
				replay = append(replay, fmt.Sprintf("%.1f", query.Replay.P50MS))
			}
			matches = matches && query.DependencyMatches
		}
		status := rec.Outcome.Status
		if rec.Outcome.Status != "pass" {
			status = fmt.Sprintf("fail@%s (%.0fs)", rec.Outcome.Phase, rec.Outcome.ElapsedSeconds)
		}
		gwStart := "-"
		if rec.Gateway.StartupSeconds > 0 {
			gwStart = fmt.Sprintf("%.1f", rec.Gateway.StartupSeconds)
		}
		fmt.Printf("| %s | %s | %d | %d | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %d | %d | %d | %v | %s |\n",
			strings.TrimSuffix(rec.ArmID, "-lifted"), caps, rec.SourceRows, rec.SourceBlocks, build, human(rec.Bundle.Bytes),
			human(rec.Bundle.HotBytes), peak, gwStart, human(rec.Gateway.DictionaryHotBytes),
			human(rec.Gateway.RSSAfterLoadBytes), human(rec.Gateway.RSSAfterWorkloadBytes), strings.Join(first, "/"),
			strings.Join(replay, "/"), rec.Totals.Release, rec.Totals.Dependency, rec.Totals.Outcome, matches, status)
	}
	return nil
}
