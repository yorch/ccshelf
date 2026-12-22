package gitdata

import "context"

// LatestTag is LatestReleaseTag with the default pattern, for the tests.
func LatestTag(ctx context.Context, root string) (string, error) {
	return LatestReleaseTag(ctx, root, "")
}
