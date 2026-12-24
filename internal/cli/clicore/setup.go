package clicore

import (
	"context"

	"github.com/yorch/ccshelf/internal/doctor"
	"github.com/yorch/ccshelf/internal/policy"
)

// NoAutoUpdate is the key of a cobra annotation. A command sets it on itself
// when it promised to write nothing and to use no network, so that the
// automatic update does not act after it.
const NoAutoUpdate = "ccshelf-no-auto-update"

// SetupProfile is a profile that resolves, with what the policy check of a run
// starts from.
type SetupProfile struct {
	View      doctor.ProfileView
	Needs     policy.Needs
	OnBlocked string
	// StrictWhy is why a run does not use --strict-mcp-config although the
	// profile asks for it. It is set only when managed policy is the reason.
	StrictWhy string
	// Matrix is the policy matrix under the account of the profile.
	Matrix *policy.Matrix
	// Runnable is true for a personal profile and for a profile that the user
	// trusts as it is now.
	Runnable bool
}

// SetupData is the result of a SetupProvider. The caller adds the policy
// findings and then calls Report.Finish.
type SetupData struct {
	Report *doctor.SetupReport
	// Policy is nil when the managed policy could not be read.
	Policy *policy.Policy
	// Matrix is the policy matrix under the default account.
	Matrix   *policy.Matrix
	Profiles []SetupProfile
}

// SetupProvider checks the setup of this machine for "ccshelf doctor". It
// writes nothing and uses no network. internal/cli wires the implementation of
// the launcher into the org commands, which never import the launcher.
type SetupProvider func(ctx context.Context, c *Context) (*SetupData, error)
