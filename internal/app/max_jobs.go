package app

import (
	"context"
	"errors"
	"log"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const maxJobsCooldown = 30 * time.Minute

type maxJobsBackoff struct {
	Limit uint64    `json:"limit"`
	Until time.Time `json:"until"`
}

func (a *App) activeMaxJobsBackoff(now time.Time) *maxJobsBackoff {
	a.maxJobsMu.Lock()
	defer a.maxJobsMu.Unlock()
	if !now.Before(a.maxJobsBackoff.Until) {
		return nil
	}
	backoff := a.maxJobsBackoff
	return &backoff
}

func (a *App) maxJobsForBuild(ctx context.Context, dir string) string {
	configured := a.configuredMaxJobs(ctx)
	backoff := a.activeMaxJobsBackoff(time.Now())
	if backoff == nil {
		return configured
	}

	var jobs uint64
	if configured == "" {
		var err error
		jobs, err = inheritedMaxJobs(ctx, dir)
		if err != nil {
			log.Printf("read Nix max-jobs for OOM backoff: %v", err)
			return configured
		}
		backoff = a.activeMaxJobsBackoff(time.Now())
		if backoff == nil {
			return configured
		}
	} else {
		jobs, _ = strconv.ParseUint(configured, 10, 32)
	}
	if jobs <= backoff.Limit {
		return configured
	}
	return strconv.FormatUint(backoff.Limit, 10)
}

func inheritedMaxJobs(ctx context.Context, dir string) (uint64, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		ctx,
		"nix",
		"--extra-experimental-features",
		"nix-command flakes",
		"config",
		"show",
		"max-jobs",
	)
	cmd.Dir = dir
	output, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(strings.TrimSpace(string(output)), 10, 32)
}

// Nix may report only SIGKILL for an OOM-killed builder. Treat that as
// suspected OOM; the caller excludes cancellations initiated by NixHostForge.
var buildOOMPattern = regexp.MustCompile(
	`(?i)\b(out of memory|cannot allocate memory|oom[-_ ]?kill(?:ed)?|failed due to signal 9|builder for [^\n]+ failed with exit code 137)\b`,
)

func suspectedBuildOOM(err error, output string) bool {
	if buildOOMPattern.MatchString(output) {
		return true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		status, ok := exitErr.Sys().(syscall.WaitStatus)
		return ok && status.Signal() == syscall.SIGKILL
	}
	return false
}

func (a *App) backOffMaxJobs(jobs uint64, now time.Time) *maxJobsBackoff {
	if jobs <= 1 {
		return nil
	}
	a.maxJobsMu.Lock()
	defer a.maxJobsMu.Unlock()
	limit := jobs / 2
	if now.Before(a.maxJobsBackoff.Until) {
		// A build started before the backoff may finish after a build that
		// already ran with fewer jobs. Never raise an active cap.
		limit = min(limit, a.maxJobsBackoff.Limit)
	}
	backoff := maxJobsBackoff{Limit: limit, Until: now.Add(maxJobsCooldown)}
	a.maxJobsBackoff = backoff
	return &backoff
}
