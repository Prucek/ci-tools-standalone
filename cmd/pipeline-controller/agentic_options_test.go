package main

import (
	"flag"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
	"sigs.k8s.io/prow/pkg/flagutil"
	"sigs.k8s.io/prow/pkg/github"
	"sigs.k8s.io/prow/pkg/labels"
)

func TestAgenticFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		fail bool
	}{
		{},
		{args: []string{"--agentic-timeout=5m", "--agentic-trusted-author=chai[bot]"}},
		{args: []string{"--agentic-timeout=0s"}, fail: true},
		{args: []string{"--agentic-trusted-author=@chai"}, fail: true},
		{args: []string{"--agentic-state-dir=/state"}, fail: true},
		{args: []string{"--agentic-state-ttl=720h"}, fail: true},
	} {
		var options agenticOptions
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		options.addFlags(fs)
		err := fs.Parse(tc.args)
		if err == nil {
			err = options.validate()
		}
		if tc.fail {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
			if len(tc.args) == 0 {
				require.Equal(t, 20*time.Minute, options.timeout)
			}
		}
	}
}

func TestAgenticEnrollmentNeedsAppAndTrustButNotStorage(t *testing.T) {
	f := newAgenticFixture(t, "auto")
	require.NoError(t, f.a.validateEnrollment())
	f.a.appID = 0
	require.ErrorContains(t, f.a.validateEnrollment(), "GitHub App")
	f.a.appID = 101
	f.a.options.trustedAuthors = flagutil.Strings{}
	require.ErrorContains(t, f.a.validateEnrollment(), "--agentic-trusted-author")
	f.a.watcher.config.Orgs[0].Repos[0].Mode.Agentic = AgenticConfig{}
	require.NoError(t, f.a.validateEnrollment())
}

func TestAgenticConfigRejectsUnsupportedOptions(t *testing.T) {
	for _, source := range []string{"mode: other", "mode: chai\ntimeout: 20m", "mode: chai\ntrusted_authors: [chai]"} {
		var cfg AgenticConfig
		require.Error(t, yaml.Unmarshal([]byte(source), &cfg))
	}
}

func TestAgenticConfigBranches(t *testing.T) {
	var cfg AgenticConfig
	require.NoError(t, yaml.Unmarshal([]byte("mode: chai\nbranches: [release-4.18, release-4.19]"), &cfg))
	require.Equal(t, []string{"release-4.18", "release-4.19"}, cfg.Branches)
	require.True(t, cfg.enabledFor("release-4.18"))
	require.False(t, cfg.enabledFor("main"))
	require.True(t, AgenticConfig{Mode: "chai"}.enabledFor("main"), "no branch list keeps every entry branch")
	require.False(t, AgenticConfig{Branches: []string{"main"}}.enabledFor("main"))
	for _, source := range []string{"branches: [main]", "mode: chai\nbranches: ['']"} {
		require.Error(t, yaml.Unmarshal([]byte(source), &cfg), source)
	}
}

// TestAgenticBranchesKeepOtherBranchesTraditional enrolls Chai on one branch of an
// entry that covers every branch: the others stay enrolled under the same trigger.
func TestAgenticBranchesKeepOtherBranchesTraditional(t *testing.T) {
	for _, mode := range []string{"auto", "lgtm"} {
		t.Run(mode, func(t *testing.T) {
			f := newAgenticFixture(t, mode)
			w := f.a.watcher
			if mode == "lgtm" {
				w = f.a.lgtmWatcher
			}
			entry := &w.config.Orgs[0].Repos[0]
			entry.Branches = nil
			entry.Mode.Agentic.Branches = []string{"release-4.18"}

			cfg, enabled := f.a.repoConfig("org", "repo", "main")
			require.False(t, enabled)
			require.Equal(t, mode, cfg.Trigger, "the branch stays enrolled for traditional scheduling")
			require.False(t, f.a.hasRepo("org", "other"))
			require.True(t, f.a.hasRepo("org", "repo"))
			_, enabled = f.a.repoConfig("org", "repo", "release-4.18")
			require.True(t, enabled)

			if mode == "lgtm" {
				f.gh.pr.Labels = []github.Label{{Name: labels.LGTM}}
			} else {
				f.passFirstStage()
			}
			f.reconcile(t, nil)
			require.Empty(t, f.gh.checks, "no Chai gate on a branch outside agentic.branches")
		})
	}
}
