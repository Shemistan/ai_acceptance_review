package recheck

import (
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/snapshot"
)

// UnitFiles follows import and request edges from consumers to providers.
// Files outside independent units (including shared configuration, fixtures
// and schemas) belong to every build. Unknown unit identities conservatively
// include the complete snapshot.
func UnitFiles(snap snapshot.Snapshot, index discovery.Result, units []string) []string {
	roots := map[string]string{}
	for _, u := range index.Units {
		roots[u.ID] = u.Root
	}
	needed := map[string]bool{}
	all := len(units) == 0
	for _, id := range units {
		if roots[id] == "" || roots[id] == "." {
			all = true
		}
		needed[id] = true
	}
	edges := map[string][]string{}
	for _, signal := range index.Signals {
		if signal.Target != "" {
			edges[signal.Unit] = append(edges[signal.Unit], signal.Target)
		}
	}
	queue := slices.Clone(units)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, target := range edges[id] {
			if needed[target] {
				continue
			}
			if roots[target] == "" || roots[target] == "." {
				all = true
			}
			needed[target] = true
			queue = append(queue, target)
		}
	}
	var files []string
	for _, f := range snap.Files {
		shared := true
		for _, u := range index.Units {
			if u.Root == "." || !strings.HasPrefix(f.Path, u.Root+"/") {
				continue
			}
			if needed[u.ID] || u.Kind == "library" || u.Kind == "workspace" {
				shared = true
				break
			}
			shared = false
		}
		if all || shared {
			files = append(files, f.Path)
		}
	}
	return files
}
