// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/chaunsin/netease-cloud-music/api/eapi"
)

func TestDailySongShareFlagErrors(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"draw", "--delete"}, "--delete cannot be used with 'share draw'. 'ncmctl share --delete' deletes only the note it publishes"},
		{[]string{"status", "-D"}, "--delete cannot be used with 'share status'. 'ncmctl share --delete' deletes only the note it publishes"},
		{[]string{"draw", "--dry-run"}, "--dry-run cannot be used with 'share draw'. Use 'ncmctl share --dry-run' to preview a note without publishing"},
		{[]string{"status", "--dry-run"}, "--dry-run cannot be used with 'share status'. Use 'ncmctl share --dry-run' to preview a note without publishing"},
		{[]string{"draw", "--dry-run", "--delete"}, "'share draw' does not support --delete or --dry-run"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			cmd := NewDailySongShare(&Root{}, nil).Command()
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			cmd.SetArgs(tt.args)
			require.EqualError(t, cmd.Execute(), tt.want)
		})
	}
}

func TestDailySongShareValidateMessageAndDelete(t *testing.T) {
	c := NewDailySongShare(&Root{}, nil)
	c.opts.Message = "一二三四五六七八九"
	require.ErrorContains(t, c.validate(), "10 Unicode")

	c.opts.Message = "一二三四五六七八九十"
	c.opts.Delete = true
	require.NoError(t, c.validate())
}

func TestClassifyDailySongShareGuide(t *testing.T) {
	tests := []struct {
		name            string
		status          string
		already         bool
		activity, cycle int64
		want            dailySongState
	}{
		{"completed", "registered", true, 1, 1, stateCompleted},
		{"not registered NOREGISTER", "NOREGISTER", false, 1, 1, stateNotRegistered},
		{"registered REGISTER", "REGISTER", false, 1, 1, stateIsRegister},
		{"unknown status", "其他", false, 1, 1, dailySongState("unknow status: 其他")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := &eapi.DailySongShareRegistrationGuideResp{}
			g.Data.RegisterStatus = tt.status
			g.Data.ActivityId, g.Data.ActivityCycleId = tt.activity, tt.cycle
			g.Data.RegisteredGuide.AlreadyPubEvent = tt.already
			assert.Equal(t, tt.want, classifyGuide(g))
		})
	}
}
