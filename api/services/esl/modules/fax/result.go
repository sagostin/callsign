package fax

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/fiorix/go-eventsocket/eventsocket"
)

// resultVars are the channel variables SpanDSP leaves after a fax, kept on
// the attempt as JSON.
var resultVars = []string{
	"fax_success", "fax_result_code", "fax_result_text",
	"fax_document_transferred_pages", "fax_document_total_pages",
	"fax_image_resolution", "fax_file_image_resolution", "fax_image_pixel_size",
	"fax_file_image_pixel_size", "fax_image_size",
	"fax_bad_rows", "fax_longest_bad_row_run", "fax_encoding", "fax_encoding_name",
	"fax_transfer_rate", "fax_ecm_used", "fax_ecm_requested", "fax_t38_status", "fax_v17_disabled",
	"fax_local_station_id", "fax_remote_station_id", "fax_remote_country",
	"fax_remote_vendor", "fax_remote_model", "fax_trace_file", "fax_filename",
}

// pageResult is one page's report from spandsp::rxfaxpageresult.
type pageResult struct {
	Page             int    `json:"page"`
	BadRows          int    `json:"bad_rows"`
	LongestBadRowRun int    `json:"longest_bad_row_run"`
	Encoding         string `json:"encoding,omitempty"`
	Resolution       string `json:"resolution,omitempty"`
	PixelSize        string `json:"pixel_size,omitempty"`
	Size             int    `json:"size"`
}

// faxResult is what a fax call achieved, from the rxfax completion's
// variables and SpanDSP's events.
type faxResult struct {
	Success          bool
	ResultCode       int
	ResultText       string
	TotalPages       int
	TransferredPages int
	TransferRate     int
	ECM              bool
	V17Disabled      bool
	T38Status        string
	RemoteID         string
	BadRows          int
	Negotiations     int
	HangupCause      string
	Vars             map[string]string
	Pages            []pageResult
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func on(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "1" || s == "on" || s == "true" || s == "yes"
}

// addVars takes the fax_* variables from a channel event (the rxfax
// completion or the hangup), where go-eventsocket names them
// "Variable_<name>". A value already set is kept unless the new one says
// more (success only ever turns on).
func (r *faxResult) addVars(get func(string) string) {
	if r.Vars == nil {
		r.Vars = map[string]string{}
	}
	for _, name := range resultVars {
		if v := get("Variable_" + name); v != "" {
			r.Vars[name] = v
		}
	}
	r.fromVars()
	if c := get("Hangup-Cause"); c != "" && r.HangupCause == "" {
		r.HangupCause = c
	}
	if c := get("Variable_hangup_cause"); c != "" && r.HangupCause == "" {
		r.HangupCause = c
	}
}

// fromVars fills the typed fields from Vars.
func (r *faxResult) fromVars() {
	v := r.Vars
	if on(v["fax_success"]) {
		r.Success = true
	}
	if s := v["fax_result_code"]; s != "" {
		r.ResultCode = atoi(s)
	}
	if s := v["fax_result_text"]; s != "" {
		r.ResultText = s
	}
	if n := atoi(v["fax_document_total_pages"]); n > r.TotalPages {
		r.TotalPages = n
	}
	if n := atoi(v["fax_document_transferred_pages"]); n > r.TransferredPages {
		r.TransferredPages = n
	}
	if n := atoi(v["fax_transfer_rate"]); n > 0 {
		r.TransferRate = n
	}
	if on(v["fax_ecm_used"]) {
		r.ECM = true
	}
	if on(v["fax_v17_disabled"]) {
		r.V17Disabled = true
	}
	if s := v["fax_t38_status"]; s != "" {
		r.T38Status = s
	}
	if s := v["fax_remote_station_id"]; s != "" {
		r.RemoteID = s
	}
	if n := atoi(v["fax_bad_rows"]); n > r.BadRows {
		r.BadRows = n
	}
}

// addEvent takes a SpanDSP event (negotiation, page or final result).
func (r *faxResult) addEvent(ev *eventsocket.Event) {
	sub := strings.ToLower(ev.Get("Event-Subclass"))
	switch {
	case strings.HasSuffix(sub, "negociateresult"), strings.HasSuffix(sub, "negotiateresult"):
		r.Negotiations++
		if on(ev.Get("Fax-Ecm-Used")) {
			r.ECM = true
		}
		if s := ev.Get("Fax-T38-Status"); s != "" {
			r.T38Status = s
		}
		if s := ev.Get("Fax-Remote-Station-Id"); s != "" {
			r.RemoteID = s
		}
		if n := atoi(ev.Get("Fax-Transfer-Rate")); n > 0 {
			r.TransferRate = n
		}
	case strings.HasSuffix(sub, "pageresult"):
		p := pageResult{
			Page:             atoi(ev.Get("Fax-Document-Transferred-Pages")),
			BadRows:          atoi(ev.Get("Fax-Bad-Rows")),
			LongestBadRowRun: atoi(ev.Get("Fax-Longest-Bad-Row-Run")),
			Encoding:         ev.Get("Fax-Encoding-Name"),
			Resolution:       ev.Get("Fax-Image-Resolution"),
			PixelSize:        ev.Get("Fax-Image-Pixel-Size"),
			Size:             atoi(ev.Get("Fax-Image-Size")),
		}
		if p.Page == 0 {
			p.Page = len(r.Pages) + 1
		}
		r.Pages = append(r.Pages, p)
		if p.Page > r.TransferredPages {
			r.TransferredPages = p.Page
		}
		if p.BadRows > r.BadRows {
			r.BadRows = p.BadRows
		}
	case strings.HasSuffix(sub, "faxresult"):
		if on(ev.Get("Fax-Success")) {
			r.Success = true
		}
		if s := ev.Get("Fax-Result-Code"); s != "" {
			r.ResultCode = atoi(s)
		}
		if s := ev.Get("Fax-Result-Text"); s != "" {
			r.ResultText = s
		}
		if n := atoi(ev.Get("Fax-Document-Total-Pages")); n > r.TotalPages {
			r.TotalPages = n
		}
		if n := atoi(ev.Get("Fax-Document-Transferred-Pages")); n > r.TransferredPages {
			r.TransferredPages = n
		}
		if s := ev.Get("Fax-Remote-Station-Id"); s != "" {
			r.RemoteID = s
		}
		if on(ev.Get("Fax-Ecm-Used")) {
			r.ECM = true
		}
	}
}

// outcome is success, partial (pages arrived, then it failed) or failure.
func (r *faxResult) outcome() string {
	switch {
	case r.Success:
		return "success"
	case r.TransferredPages > 0:
		return "partial"
	}
	return "failure"
}

func (r *faxResult) varsJSON() string {
	if len(r.Vars) == 0 {
		return ""
	}
	b, _ := json.Marshal(r.Vars)
	return string(b)
}

func (r *faxResult) pagesJSON() string {
	if len(r.Pages) == 0 {
		return ""
	}
	b, _ := json.Marshal(r.Pages)
	return string(b)
}
