package setup

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/settings"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Status is a step's light on the review page.
type Status string

// The statuses. Finishing needs every step out of red.
const (
	StatusGreen Status = "green"
	StatusAmber Status = "amber"
	StatusRed   Status = "red"
)

// The built-in steps, in order. Integrations go between site and review.
const (
	StepToken  = "token"
	StepAdmin  = "admin"
	StepSite   = "site"
	StepReview = "review"
)

// readyTimeout bounds the database check in the token step.
const readyTimeout = 2 * time.Second

// Step is one wizard step that saves settings.
type Step struct {
	// Name is the step's id in the URL, for example "email".
	Name string
	// Settings are the keys the step shows and saves, in order.
	Settings []string
	// Tests are the names of the step's test buttons, from Config.Tests.
	Tests []string
	// Optional steps can be skipped. Every integration is optional.
	Optional bool
	// Done reports whether the step is filled in enough: green when it is,
	// otherwise red, or amber for an optional step. Nil means always done.
	Done func(*settings.Store) bool
}

// siteStep holds the site basics. Only the public URL has no default.
var siteStep = Step{
	Name: StepSite,
	Settings: []string{
		settings.SiteName.Name(),
		settings.PublicURL.Name(),
		settings.DefaultLanguage.Name(),
		settings.TimeZone.Name(),
		settings.SignupOpen.Name(),
		settings.NoIndex.Name(),
		settings.UpdateCheck.Name(),
	},
	Done: func(cfg *settings.Store) bool { return settings.Get(cfg, settings.PublicURL) != "" },
}

// buildSteps puts the steps in order and checks the integrations.
func buildSteps(integrations []Step) ([]Step, error) {
	steps := []Step{{Name: StepToken}, {Name: StepAdmin}, siteStep}
	for _, in := range integrations {
		if in.Name == "" || slices.ContainsFunc(steps, func(s Step) bool { return s.Name == in.Name }) || in.Name == StepReview {
			return nil, fmt.Errorf("setup: integration step %q has no name or a taken one", in.Name)
		}
		in.Optional = true
		steps = append(steps, in)
	}
	return append(steps, Step{Name: StepReview}), nil
}

// savesSettings reports whether a step takes PUT /api/setup/steps/{step}
// with settings.
func (st Step) savesSettings() bool { return len(st.Settings) > 0 }

func (s *Setup) step(name string) (Step, bool) {
	i := slices.IndexFunc(s.steps, func(st Step) bool { return st.Name == name })
	if i < 0 {
		return Step{}, false
	}
	return s.steps[i], true
}

// checks is what the token step shows.
type checks struct {
	Version    string `json:"version"`
	Database   bool   `json:"database"`
	Migrations bool   `json:"migrations"`
}

// stepView is one step as GET /api/setup shows it.
type stepView struct {
	Name     string          `json:"name"`
	Status   Status          `json:"status"`
	Optional bool            `json:"optional"`
	Skipped  bool            `json:"skipped"`
	Settings []settings.Info `json:"settings,omitempty"`
	Tests    []string        `json:"tests,omitempty"`
	Checks   *checks         `json:"checks,omitempty"`
}

// overview is the answer to GET /api/setup.
type overview struct {
	CurrentStep string     `json:"current_step"`
	Steps       []stepView `json:"steps"`
}

// overview works out every step's status. The current step is the first
// one that is neither green nor skipped, or review when there is none.
func (s *Setup) overview(ctx context.Context, st store.SetupState) (overview, error) {
	out := overview{CurrentStep: StepReview, Steps: make([]stepView, 0, len(s.steps))}
	worst := StatusGreen
	for _, step := range s.steps {
		v, err := s.view(ctx, step, st)
		if err != nil {
			return overview{}, err
		}
		if step.Name == StepReview {
			v.Status = worst
		} else {
			worst = worse(worst, v.Status)
			if out.CurrentStep == StepReview && v.Status != StatusGreen && !v.Skipped {
				out.CurrentStep = step.Name
			}
		}
		out.Steps = append(out.Steps, v)
	}
	return out, nil
}

func (s *Setup) view(ctx context.Context, step Step, st store.SetupState) (stepView, error) {
	v := stepView{
		Name:     step.Name,
		Status:   StatusGreen,
		Optional: step.Optional,
		Skipped:  slices.Contains(st.SkippedSteps, step.Name),
		Tests:    step.Tests,
	}
	switch step.Name {
	case StepToken:
		c := s.checks(ctx)
		v.Checks = &c
		if !c.Database || !c.Migrations {
			v.Status = StatusRed
		}
		return v, nil
	case StepAdmin:
		exists, err := s.cfg.Auth.HasAdmin(ctx)
		if err != nil {
			return stepView{}, err
		}
		if !exists {
			v.Status = StatusRed
		}
		return v, nil
	case StepReview:
		return v, nil
	}
	v.Settings = make([]settings.Info, 0, len(step.Settings))
	for _, key := range step.Settings {
		info, err := s.cfg.Settings.Describe(key)
		if err != nil {
			return stepView{}, err
		}
		v.Settings = append(v.Settings, info)
	}
	if step.Done != nil && !step.Done(s.cfg.Settings) {
		v.Status = StatusRed
		if step.Optional {
			v.Status = StatusAmber
		}
	}
	return v, nil
}

func (s *Setup) checks(ctx context.Context) checks {
	c := checks{Version: s.cfg.Version}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	if s.cfg.Ready == nil || s.cfg.Ready(ctx) == nil {
		c.Database = true
	}
	if s.cfg.UpToDate == nil {
		c.Migrations = true
	} else if ok, err := s.cfg.UpToDate(ctx); err == nil {
		c.Migrations = ok
	}
	if !c.Database {
		c.Migrations = false
	}
	return c
}

func worse(a, b Status) Status {
	rank := map[Status]int{StatusGreen: 0, StatusAmber: 1, StatusRed: 2}
	if rank[b] > rank[a] {
		return b
	}
	return a
}
