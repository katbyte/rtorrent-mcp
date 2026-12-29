package workarounds_test

import (
	"testing"

	"github.com/katbyte/pandorest/config"
	"github.com/katbyte/pandorest/importer"
	pandorest "github.com/katbyte/pandorest/importer/workarounds"
	"github.com/katbyte/pandorest/openapi"
	"github.com/katbyte/rtorrent-mcp/sdk/pandorest/workarounds"
)

// root is the repository root from this package, which is where the service's paths are relative to.
const root = "../../.."

// load reads a fresh copy of the list of commands, the highest release there is, as pandorest's importer reads it.
func load(service string) (*openapi.Spec, error) {
	svc, _ := config.Find(workarounds.Services, service)
	svc, err := svc.In(root).Resolve()
	if err != nil {
		return nil, err
	}

	return importer.LoadDocument(svc, nil)
}

// Every workaround fixes something the list has, and would notice it gone: one a newer list no longer needs fails the import and names itself,
// rather than doing nothing for ever.
func TestWorkarounds(t *testing.T) {
	t.Parallel()

	if err := pandorest.Verify(workarounds.All, load); err != nil {
		t.Fatal(err)
	}
}

func TestServices(t *testing.T) {
	t.Parallel()

	svc, ok := config.Find(workarounds.Services, workarounds.Service)
	if !ok {
		t.Fatalf("no service named %s", workarounds.Service)
	}
	svc, err := svc.In(root).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if svc.Version == "" || svc.Spec == "" || svc.Definitions == "" {
		t.Errorf("the service resolved to %+v: a list and where its definitions go", svc)
	}

	for _, w := range workarounds.All {
		if w.Service() != workarounds.Service {
			t.Errorf("%s is for %s, which is no service here", w.Name(), w.Service())
		}
	}
}

// A workaround that cannot find what it fixes says so: the command it fixes taken out of the list fails it.
func TestWorkaroundsNoticeACommandGone(t *testing.T) {
	t.Parallel()

	gone := map[string]string{
		"rtorrent-legacy-names": "d.directory_base.set",
	}
	for _, w := range workarounds.All {
		t.Run(w.Name(), func(t *testing.T) {
			t.Parallel()

			command, ok := gone[w.Name()]
			if !ok {
				t.Fatalf("%s is not given a command to take away here", w.Name())
			}
			spec, err := load(workarounds.Service)
			if err != nil {
				t.Fatal(err)
			}
			delete(spec.Paths, command)
			if err := w.Apply(spec); err == nil {
				t.Errorf("applied with %s taken out, it did not fail", command)
			}
		})
	}
}
