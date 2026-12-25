package trust

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yorch/ccshelf/internal/config"
	"github.com/yorch/ccshelf/internal/names"
	"github.com/yorch/ccshelf/internal/orgconfig"
)

// ProtectionVersion is the format version of the protection record.
const ProtectionVersion = 1

const (
	maxProtectionSources = 1000
	maxProtectionText    = 4096
)

// protectionWait is how long UpdateProtection waits for another process. It is
// short, because a run must not wait for a record that only helps to compare.
const protectionWait = 2 * time.Second

// Protection is what a git source protected when ccshelf last read it (SR3).
// It holds no trust. The key is the identity that config.SameSource compares,
// without the ref, so a change of the pin by hand is compared too.
type Protection struct {
	Source config.GitIdentity
	// Ref is the tag, commit id or "branch:<name>" (SourceConfig.TrustRef).
	Ref string
	// Commit is the commit that had all of the names.
	Commit string
	// Plugins and MCP are the names, sorted.
	Plugins, MCP []string
}

type protectionJSON struct {
	URL     string   `json:"url"`
	Folder  string   `json:"folder"`
	Ref     string   `json:"ref"`
	Commit  string   `json:"commit"`
	Plugins []string `json:"plugins"`
	MCP     []string `json:"mcp"`
}

type protectionFile struct {
	Version int              `json:"version"`
	Sources []protectionJSON `json:"sources"`
}

// Protects reports whether the record has a name.
func (p Protection) Protects() bool { return len(p.Plugins)+len(p.MCP) > 0 }

// Missing returns the names of p that now does not have.
func (p Protection) Missing(now Protection) (plugins, mcp []string) {
	return missingNames(p.Plugins, now.Plugins), missingNames(p.MCP, now.MCP)
}

// Merge returns the record after the source was read as now. The names in
// accepted leave the record, and new names enter it. Any other missing name
// stays, and then the ref and the commit stay too, because they say where the
// missing name was last seen.
func (p Protection) Merge(now, accepted Protection) Protection {
	plugins, mcp := p.Missing(now)
	plugins, mcp = missingNames(plugins, accepted.Plugins), missingNames(mcp, accepted.MCP)
	out := now
	if len(plugins)+len(mcp) > 0 {
		out.Ref, out.Commit = p.Ref, p.Commit
	}
	out.Plugins = sortedNames(append(plugins, now.Plugins...))
	out.MCP = sortedNames(append(mcp, now.MCP...))
	return out
}

func missingNames(list, have []string) []string {
	var out []string
	for _, n := range list {
		if !slices.Contains(have, n) {
			out = append(out, n)
		}
	}
	return out
}

func sortedNames(list []string) []string {
	out := slices.Clone(list)
	sort.Strings(out)
	return slices.Compact(out)
}

// Validate reports a value or a number of names that the record does not take.
func (p Protection) Validate() error {
	plain := func(s string) bool {
		return s != "" && len(s) <= maxProtectionText && !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
	}
	switch {
	case !plain(p.Source.URL) || !plain(p.Source.Folder) || !plain(p.Ref):
		return errors.New("a source has an invalid url, folder or ref")
	case !names.FullSHA.MatchString(p.Commit):
		return errors.New("a source has an invalid commit")
	case len(p.Plugins) > maxItems || len(p.MCP) > maxItems:
		return errors.New("a source has too many names")
	}
	for _, n := range p.Plugins {
		if !orgconfig.ValidPluginID(n) {
			return fmt.Errorf("invalid plugin id %q", n)
		}
	}
	for _, n := range p.MCP {
		if !orgconfig.ValidMCPLabel(n) {
			return fmt.Errorf("invalid MCP server label %q", n)
		}
	}
	return nil
}

// ReadProtection reads the protection record at path (config.ProtectionPath)
// with the file checks of the lockfile. A missing file is an empty record. A
// file that is not valid is an error.
func ReadProtection(path string) (map[config.GitIdentity]Protection, error) {
	b, err := readStateFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[config.GitIdentity]Protection{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the protection record: %w", err)
	}
	return parseProtection(path, b)
}

func parseProtection(path string, b []byte) (map[config.GitIdentity]Protection, error) {
	bad := func(err error) (map[config.GitIdentity]Protection, error) {
		return nil, fmt.Errorf("protection record %s: %w", path, err)
	}
	var f protectionFile
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return bad(err)
	}
	if f.Version != ProtectionVersion {
		return bad(fmt.Errorf("version %d is not known. This ccshelf understands version %d", f.Version, ProtectionVersion))
	}
	if len(f.Sources) > maxProtectionSources {
		return bad(errors.New("too many sources"))
	}
	out := make(map[config.GitIdentity]Protection, len(f.Sources))
	for _, j := range f.Sources {
		p := Protection{
			Source: config.GitIdentity{URL: j.URL, Folder: j.Folder}, Ref: j.Ref, Commit: j.Commit,
			Plugins: sortedNames(j.Plugins), MCP: sortedNames(j.MCP),
		}
		if err := p.Validate(); err != nil {
			return bad(err)
		}
		if _, dup := out[p.Source]; dup {
			return bad(errors.New("a source is there twice"))
		}
		out[p.Source] = p
	}
	return out, nil
}

// UpdateProtection changes the protection record at path and returns the
// result. It holds the lock of the file while it reads the file again, calls
// change and replaces the file, so parallel processes do not lose an entry.
// change can run on newer content than the caller read before. Nothing is
// written when change changes nothing, or when the file on disk is not valid.
func UpdateProtection(path string, change func(map[config.GitIdentity]Protection)) (map[config.GitIdentity]Protection, error) {
	unlock, err := lockStateFor(path, protectionWait)
	if err != nil {
		return nil, err
	}
	defer unlock()
	all, err := ReadProtection(path)
	if err != nil {
		return nil, err
	}
	before, err := encodeProtection(all)
	if err != nil {
		return nil, err
	}
	change(all)
	after, err := encodeProtection(all)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(before, after) {
		return all, nil
	}
	// A file that a later command refuses must never be written.
	back, err := parseProtection(path, after)
	if err != nil {
		return nil, fmt.Errorf("the new content is not valid, so nothing was written: %w", err)
	}
	if err := writeStateFile(path, after); err != nil {
		return nil, fmt.Errorf("writing the protection record: %w", err)
	}
	return back, nil
}

func encodeProtection(all map[config.GitIdentity]Protection) ([]byte, error) {
	f := protectionFile{Version: ProtectionVersion, Sources: make([]protectionJSON, 0, len(all))}
	for _, p := range all {
		f.Sources = append(f.Sources, protectionJSON{
			URL: p.Source.URL, Folder: p.Source.Folder, Ref: p.Ref, Commit: p.Commit,
			Plugins: append([]string{}, p.Plugins...), MCP: append([]string{}, p.MCP...),
		})
	}
	sort.Slice(f.Sources, func(i, j int) bool {
		a, b := f.Sources[i], f.Sources[j]
		if a.URL != b.URL {
			return a.URL < b.URL
		}
		return a.Folder < b.Folder
	})
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encoding the protection record: %w", err)
	}
	return append(b, '\n'), nil
}

// Equal reports whether p and q are the same record.
func (p Protection) Equal(q Protection) bool {
	return p.Source == q.Source && p.Ref == q.Ref && p.Commit == q.Commit &&
		slices.Equal(p.Plugins, q.Plugins) && slices.Equal(p.MCP, q.MCP)
}
