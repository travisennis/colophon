package library

import "time"

// As in book-agent, prefer birth time over modification time. A copied,
// synced or future-dated file cannot have arrived after we first saw it.
func estimateAdded(birth, modified, observed time.Time) time.Time {
	for _, date := range []time.Time{birth, modified} {
		if date.After(time.Unix(0, 0)) && !date.After(observed) && nsToTime(timeToNs(date)).Equal(date) {
			return date.UTC()
		}
	}
	return observed
}

// Pre-migration caches kept only the latest generation. Each scan gave
// all new editions one timestamp. If every generation is represented,
// the oldest date is certainly the initial import. Otherwise only infer
// it for an older, shared batch, never for a lone book or the latest scan.
func initialBatch(generation int64, updated time.Time, pubs []Publication) time.Time {
	var earliest time.Time
	counts := make(map[time.Time]int)
	for _, p := range pubs {
		counts[p.Added]++
		if earliest.IsZero() || p.Added.Before(earliest) {
			earliest = p.Added
		}
	}
	if int64(len(counts)) == generation || (counts[earliest] > 1 && earliest.Before(updated)) {
		return earliest
	}
	return time.Time{}
}
