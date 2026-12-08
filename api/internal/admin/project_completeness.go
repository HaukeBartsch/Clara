package admin

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"csms/api/internal/db"
)

// --- GET /api/v1/projects/{id}/completeness (§4.13, REQ-API-194) ---

// projectCompletenessTotal is the project's completeness count: the sums of
// the record counts of REQ-API-171 over the visible records — a plain sum, so
// every counted field weighs the same whichever instrument holds it.
type projectCompletenessTotal struct {
	Records int `json:"records"`
	Filled  int `json:"filled"`
	Visible int `json:"visible"`
}

// projectCompletenessLine is one line of the streamed answer: the running
// total after each chunk of records, then the end line carrying the total.
type projectCompletenessLine struct {
	End bool `json:"end,omitempty"`
	projectCompletenessTotal
}

// projectCompleteness answers the completeness of the whole project
// (REQ-API-194): the record counts of record-completeness, summed. It reads
// exactly what record-completeness reads — the same scope, design and chunks
// (REQ-API-171/172) — and keeps only the running sums, so no per-record count
// and no value leaves the handler. A request whose Accept lists NDJSON gets a
// running total per chunk and then the end line, so a caller of a large
// project sees progress and is never left waiting for the first byte; any
// other gets the total as one object once every chunk is read. No audit row
// (ASM-AUD-2), like the reads it sums.
func (h *Handler) projectCompleteness(w http.ResponseWriter, r *http.Request) {
	sc, ok := h.loadStatusScope(w, r)
	if !ok {
		return
	}
	fields, err := h.Store.ListFields(r.Context(), sc.projectID)
	if err != nil {
		errInternal(w)
		return
	}
	dict := newComplDict(fields, sc.instruments)
	nameOf := make(map[int64]string, len(sc.instruments))
	for _, in := range sc.instruments {
		nameOf[in.ID] = in.Name
	}

	ctx := r.Context()
	var total projectCompletenessTotal
	add := func(ctx context.Context, chunk []db.RecordEntity) error {
		rows, err := h.completenessOf(ctx, sc, dict, nameOf, chunk)
		if err != nil {
			return err
		}
		for _, row := range rows {
			total.Filled += row.Filled
			total.Visible += row.Visible
		}
		total.Records += len(rows)
		return nil
	}
	chunkAt := func(start int) []db.RecordEntity {
		return sc.visible[start:min(start+statusChunk, len(sc.visible))]
	}

	if !acceptsNDJSON(r.Header.Get("Accept")) {
		for start := 0; start < len(sc.visible); start += statusChunk {
			if err := add(ctx, chunkAt(start)); err != nil {
				errInternal(w)
				return
			}
		}
		writeJSON(w, http.StatusOK, total)
		return
	}

	// The first chunk before the status line, as streamStatus does: a store
	// failure there is still the usual 500.
	start := 0
	if len(sc.visible) > 0 {
		if err := add(ctx, chunkAt(0)); err != nil {
			errInternal(w)
			return
		}
		start = statusChunk
	}
	w.Header().Set("Content-Type", ndjsonType)
	w.WriteHeader(http.StatusOK)
	out := bufio.NewWriter(w)
	flusher := http.NewResponseController(w)
	write := func(line projectCompletenessLine) error {
		b, err := json.Marshal(line)
		if err != nil {
			return err
		}
		if _, err := out.Write(append(b, '\n')); err != nil {
			return err
		}
		if err := out.Flush(); err != nil {
			return err
		}
		_ = flusher.Flush()
		return nil
	}
	if len(sc.visible) > 0 && write(projectCompletenessLine{projectCompletenessTotal: total}) != nil {
		return
	}
	for ; start < len(sc.visible); start += statusChunk {
		if err := add(ctx, chunkAt(start)); err != nil {
			// Cut short: no end line, so a partial sum cannot pass for the
			// project's (REQ-API-172).
			if ctx.Err() == nil {
				slog.Error("project completeness cut short", "path", r.URL.Path, "records_counted", total.Records, "err", err)
			}
			return
		}
		if write(projectCompletenessLine{projectCompletenessTotal: total}) != nil {
			return
		}
	}
	_ = write(projectCompletenessLine{End: true, projectCompletenessTotal: total})
}
