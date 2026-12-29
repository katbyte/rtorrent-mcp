package rtorrentrpc

// multicall.go sends several commands as one request, which XML-RPC's system.multicall does and rTorrent's own list of commands does not
// have: rTorrent runs them in order and answers each, so a caller reading many things pays for one round trip.

import (
	"context"
	"encoding/json"
	"fmt"
)

// Request is one command of a Multicall, as Call takes one.
type Request struct {
	Method string
	Params []any
}

// Multicall sends every request at once and decodes each answer into the matching into, or leaves it alone where that is nil. Each request
// is answered or refused on its own: the errors hold a *client.CallError for each refused, nil for each answered. The error alone is for the
// request as a whole, which failed when it is not nil.
func (c *Conn) Multicall(ctx context.Context, requests []Request, into []any) ([]error, error) {
	if into != nil && len(into) != len(requests) {
		return nil, fmt.Errorf("system.multicall: %d requests and %d places to decode them into", len(requests), len(into))
	}

	calls := make([]map[string]any, len(requests))
	for i, r := range requests {
		if r.Method == "" {
			return nil, fmt.Errorf("system.multicall: request %d names no command", i)
		}
		calls[i] = map[string]any{"methodName": r.Method, "params": spread(r.Params)}
	}

	// the answers are not handed on as one, but each as the answer of the command it answers
	var items []item
	var notList string
	var data []byte
	if err := c.exchange(ctx, "system.multicall", []any{calls}, func(s *scanner) (err error) {
		items, notList, err = s.items()
		data = s.out

		return err
	}); err != nil {
		return nil, err
	}
	if notList != "" {
		return nil, fmt.Errorf("system.multicall: answered %s, not a list", notList)
	}
	if len(items) != len(requests) {
		return nil, fmt.Errorf("system.multicall: %d requests answered %d times", len(requests), len(items))
	}

	errs := make([]error, len(requests))
	for i, it := range items {
		method, a := requests[i].Method, data[it.start:it.end]
		switch {
		case it.unsupported != nil:
			errs[i] = fmt.Errorf("%s: %w", method, it.unsupported)
		case a[0] == '[':
			// an answer comes as a list of the one value
			var values []json.RawMessage
			if err := json.Unmarshal(a, &values); err != nil || len(values) != 1 {
				errs[i] = fmt.Errorf("%s: answered %d values in a multicall, not one", method, len(values))

				continue
			}
			var place any
			if into != nil {
				place = into[i]
			}
			errs[i] = c.take(method, values[0], place)
		case a[0] == '{':
			// a refusal is a record of its code and words
			var m map[string]any
			if err := json.Unmarshal(a, &m); err != nil || m["faultCode"] == nil {
				errs[i] = fmt.Errorf("%s: answered a record in a multicall that is not a refusal: %s", method, a)

				continue
			}
			errs[i] = callError(method, faultIn(m))
		default:
			errs[i] = fmt.Errorf("%s: answered %s in a multicall, not a list or a refusal", method, kindOf(a))
		}
	}

	return errs, nil
}
