package broker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/thortain/tendril-public/internal/protocol"
)

type jobListQuery struct {
	limit, offset          int
	deviceID, route, state string
	requestID              string

	since, until string // normalized whole-second UTC, see createdSecond
}

func parseJobListQuery(raw string) (jobListQuery, error) {
	q := jobListQuery{limit: 50}
	if len(raw) > 4096 {
		return q, fmt.Errorf("job query exceeds 4096 bytes")
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return q, fmt.Errorf("invalid job query encoding")
	}
	for key, items := range values {
		if len(items) != 1 || items[0] == "" {
			return q, fmt.Errorf("query parameter %s requires one nonempty value", key)
		}
		value := items[0]
		switch key {
		case "limit", "offset":
			for _, c := range value {
				if c < '0' || c > '9' {
					return q, fmt.Errorf("%s must be an unsigned decimal integer", key)
				}
			}
			n, err := strconv.ParseUint(value, 10, 31)
			if err != nil {
				return q, fmt.Errorf("%s is outside the supported integer range", key)
			}
			if key == "limit" {
				if n < 1 || n > 100 {
					return q, fmt.Errorf("limit must be between 1 and 100")
				}
				q.limit = int(n)
			} else {
				q.offset = int(n)
			}
		case "request_id":
			if len(value) > 256 || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
				return q, fmt.Errorf("invalid request_id")
			}
			q.requestID = value

		case "since", "until":
			ts, e := time.Parse(time.RFC3339, value)
			if e != nil {
				return q, fmt.Errorf("%s must be an RFC3339 timestamp, for example 2026-10-31T09:00:00Z", key)
			}
			// Stored Created values are broker-assigned UTC RFC3339(Nano), and
			// history ordering already normalizes them to whole seconds.
			// Comparing the same normalized form keeps one definition of "when"
			// for ordering and filtering; accepting an offset here and
			// converting means the operator may write their own local time.
			bound := ts.UTC().Format(createdSecondLayout)
			if key == "since" {
				q.since = bound
			} else {
				q.until = bound
			}
		case "device_id", "route":
			if len(value) > 256 || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
				return q, fmt.Errorf("invalid %s", key)
			}
			if key == "device_id" {
				q.deviceID = value
			} else {
				q.route = value
			}
		case "state":
			// attention is an aggregate token, not a job state: it selects the
			// same set the summary counts report, so a filtered page can be
			// checked against those counts instead of a second definition.
			if value != "active" && value != "attention" && value != "cancelling" && value != "queued" && value != "accepted" && value != "starting" && value != "running" && !protocol.Terminal(value) {
				return q, fmt.Errorf("unknown job state")
			}
			q.state = value
		default:
			return q, fmt.Errorf("unknown query parameter %s", key)
		}
	}
	if q.since != "" && q.until != "" && q.until < q.since {
		// Both bounds are normalized fixed-width UTC, so this string compare is
		// chronological. An inverted window is an operator slip, and silently
		// answering with an empty page would look like "nothing happened then".
		return q, fmt.Errorf("until is before since")
	}
	return q, nil
}

// createdSecondLayout and createdSecond are one definition of the whole-second
// form a retained record's Created normalizes to. History ordering (see
// jobNewestOrder) and the window filters both use it, so a sub-second record
// cannot land on one side of a bound for filtering and the other side for
// ordering. Window bounds are therefore inclusive to the second.
const createdSecondLayout = "2006-01-02T15:04:05"

const createdSecond = "substr(json_extract(data,'$.created'),1,19)"

const activeJobStates = "('queued','accepted','starting','running')"
const attentionJobStates = "('failed','cancelled','timed_out','expired','outcome_unknown')"

// cancellingPredicate is one definition, shared by the global count and the
// state=cancelling filter, for the question an operator asks after pressing
// cancel: is a cancellation on record that no endpoint has confirmed yet?
// A settled job leaves this set whether it ended cancelled, failed or succeeded,
// because at that point the endpoint has reported an outcome.
const cancellingPredicate = `json_extract(data,'$.cancellation_requested')=1 AND json_extract(data,'$.state') IN ` + activeJobStates

// SQL projection avoids decoding retained request bodies and captured output
// into broker memory merely to list history. Display text is also bounded so a
// large executable/path cannot inflate a 100-row response beyond the client cap.
// Output byte counts use the length and padding of Go's base64-encoded byte
// slices, so the projection never returns or decodes those captured bytes.
const jobSummaryProjection = `json_object(
 'job_id',k,
 'history_pruned',json(CASE WHEN json_extract(data,'$.history_pruned') THEN 'true' ELSE 'false' END),
 'request_id',request_id,
 'device_id',json_extract(data,'$.request.device_id'),
 'route',substr(coalesce(json_extract(data,'$.request.route'),''),1,256),
 'profile',substr(coalesce(json_extract(data,'$.request.profile'),''),1,256),
 'operation',json_extract(data,'$.request.operation'),
 'executable',substr(coalesce(json_extract(data,'$.request.executable'),''),1,1024),
 'path',substr(coalesce(json_extract(data,'$.request.path'),''),1,1024),
 'state',json_extract(data,'$.state'),
 'created',json_extract(data,'$.created'),
 'updated',json_extract(data,'$.updated'),
 'accepted_at',json_extract(data,'$.accepted_at'),
 'started_at',json_extract(data,'$.started_at'),
 'finished_at',json_extract(data,'$.finished_at'),
 'expires',json_extract(data,'$.expires'),
 'timeout_ms',json_extract(data,'$.request.timeout_ms'),
 'cancellation_requested',json(CASE WHEN json_extract(data,'$.cancellation_requested') THEN 'true' ELSE 'false' END),
 'termination',substr(coalesce(json_extract(data,'$.result.termination'),''),1,512),
 'exit_code',json_extract(data,'$.result.exit_code'),
 'truncated',json(CASE WHEN json_extract(data,'$.result.truncated') THEN 'true' ELSE 'false' END),
 'error',substr(coalesce(json_extract(data,'$.result.error'),''),1,512),
 'stdout_bytes',(length(coalesce(json_extract(data,'$.result.stdout'),''))/4)*3 -
  CASE WHEN json_extract(data,'$.result.stdout') LIKE '%==' THEN 2
       WHEN json_extract(data,'$.result.stdout') LIKE '%=' THEN 1 ELSE 0 END,
 'stderr_bytes',(length(coalesce(json_extract(data,'$.result.stderr'),''))/4)*3 -
  CASE WHEN json_extract(data,'$.result.stderr') LIKE '%==' THEN 2
       WHEN json_extract(data,'$.result.stderr') LIKE '%=' THEN 1 ELSE 0 END
)`

// Created is assigned by the broker in UTC. Split whole seconds and fraction
// because lexicographic RFC3339Nano ordering puts a trailing Z above a decimal
// point, while SQLite's date functions round away sub-millisecond precision.
const jobNewestOrder = createdSecond + ` DESC,
 CASE WHEN substr(json_extract(data,'$.created'),20,1)='.'
 THEN CAST(substr(json_extract(data,'$.created'),20) AS REAL) ELSE 0 END DESC,
 k DESC`

// The authenticated handler holds h.mu across these queries, keeping global
// counts, filtered count and page coherent with broker writes in this process.
func (h *Host) listJobs(ctx context.Context, q jobListQuery) (protocol.JobList, error) {
	result := protocol.JobList{Jobs: []protocol.JobSummary{}, Offset: q.offset, Limit: q.limit}
	err := h.db.QueryRowContext(ctx, `SELECT count(*),
 coalesce(sum(CASE WHEN json_extract(data,'$.state') IN `+activeJobStates+` THEN 1 ELSE 0 END),0),
 coalesce(sum(CASE WHEN json_extract(data,'$.state')='succeeded' THEN 1 ELSE 0 END),0),
 coalesce(sum(CASE WHEN json_extract(data,'$.state') IN `+attentionJobStates+` THEN 1 ELSE 0 END),0),
 coalesce(sum(CASE WHEN `+cancellingPredicate+` THEN 1 ELSE 0 END),0)
 FROM job_history`).Scan(&result.Counts.Total, &result.Counts.Active, &result.Counts.Succeeded, &result.Counts.Attention, &result.Counts.Cancelling)
	if err != nil {
		return result, err
	}
	where := []string{"1=1"}
	args := []any{}
	if q.deviceID != "" {
		where = append(where, "json_extract(data,'$.request.device_id')=?")
		args = append(args, q.deviceID)
	}
	if q.route != "" {
		where = append(where, "json_extract(data,'$.request.route')=?")
		args = append(args, q.route)
	}
	if q.requestID != "" {
		// The request_id column is UNIQUE in the schema, so this is an exact
		// single-record lookup - the same key the submit path deduplicates on.
		// A miss therefore means "never submitted here" or "swept by retention",
		// not "several matches".
		where = append(where, "request_id=?")
		args = append(args, q.requestID)
	}
	if q.since != "" {
		where = append(where, createdSecond+">=?")
		args = append(args, q.since)
	}
	if q.until != "" {
		where = append(where, createdSecond+"<=?")
		args = append(args, q.until)
	}
	if q.state == "active" {
		where = append(where, "json_extract(data,'$.state') IN "+activeJobStates)
	} else if q.state == "attention" {
		// Same SQL fragment the summary counts use above, deliberately not a
		// second hand-maintained list: the card and its filtered page resolve
		// the aggregate from one definition.
		where = append(where, "json_extract(data,'$.state') IN "+attentionJobStates)
	} else if q.state == "cancelling" {
		// Same SQL fragment backs counts.cancelling above: the aggregate and the
		// filtered page resolve from one definition.
		where = append(where, cancellingPredicate)
	} else if q.state != "" {
		where = append(where, "json_extract(data,'$.state')=?")
		args = append(args, q.state)
	}
	clause := " WHERE " + strings.Join(where, " AND ")
	if err = h.db.QueryRowContext(ctx, "SELECT count(*) FROM job_history"+clause, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	args = append(args, q.limit, q.offset)
	rows, err := h.db.QueryContext(ctx, "SELECT "+jobSummaryProjection+" FROM job_history"+clause+" ORDER BY "+jobNewestOrder+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var encoded string
		if err = rows.Scan(&encoded); err != nil {
			return result, err
		}
		var job protocol.JobSummary
		if err = json.Unmarshal([]byte(encoded), &job); err != nil {
			return result, err
		}
		result.Jobs = append(result.Jobs, job)
	}
	return result, rows.Err()
}
