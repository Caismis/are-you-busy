package settings

import (
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/attention-gateway/client-windows/internal/config"
)

func testContribution(weight float64, reason string) Contribution {
	return Contribution{
		Fetched:    true,
		Supported:  true,
		Present:    true,
		Weight:     weight,
		Reason:     reason,
		State:      "working",
		ObservedAt: testNow.Add(-2 * time.Second),
		ComputedAt: testNow,
	}
}

func TestContributionParticipationUsesSharedWeightRule(t *testing.T) {
	c := testContribution(0.2, "supporting_signal")
	if !ContributionParticipating(c) {
		t.Fatal("positive server contribution weight must count as participating")
	}
	c.Weight = 0
	c.Reason = "stale_signal"
	if ContributionParticipating(c) {
		t.Fatal("zero server contribution weight must not count as participating")
	}
	c = testContribution(1, "primary_state")
	c.Present = false
	if ContributionParticipating(c) {
		t.Fatal("missing per-device contribution must not count as participating")
	}
	c.Present = true
	c.Supported = false
	if ContributionParticipating(c) {
		t.Fatal("old server without contribution support must not count as participating")
	}
}

func TestContributionTextStates(t *testing.T) {
	st := Status{}
	if got := ContributionText(LangZH, st); !strings.Contains(got, "正在读取") {
		t.Fatalf("loading text = %q", got)
	}

	st.Contribution = Contribution{Fetched: true}
	if got := ContributionText(LangZH, st); !strings.Contains(got, "旧版网关") {
		t.Fatalf("old gateway text = %q", got)
	}

	st.Contribution = Contribution{Fetched: true, Supported: true}
	if got := ContributionText(LangZH, st); !strings.Contains(got, "目前没有影响判断") || !strings.Contains(got, "没有本机信号") {
		t.Fatalf("missing device text = %q", got)
	}

	st.Contribution = testContribution(0, "stale_signal")
	if got := ContributionText(LangZH, st); !strings.Contains(got, "目前没有影响判断") || !strings.Contains(got, "信号过旧，未参与") {
		t.Fatalf("zero-weight text = %q", got)
	}

	st.Contribution = testContribution(0.754, "primary_state")
	got := ContributionText(LangZH, st)
	if !strings.Contains(got, "本机参与判断") || !strings.Contains(got, "权重 75%") || !strings.Contains(got, "决定当前状态") {
		t.Fatalf("participating zh text = %q", got)
	}
	got = ContributionText(LangEN, st)
	if !strings.Contains(got, "participates in the decision") || !strings.Contains(got, "weight 75%") || !strings.Contains(got, "decides the current state") {
		t.Fatalf("participating en text = %q", got)
	}

	st.Contribution = testContribution(0, "future_server_reason")
	if got := ContributionText(LangEN, st); !strings.Contains(got, "not influencing") || !strings.Contains(got, "future_server_reason") {
		t.Fatalf("future reason must still render explicit non-participation: %q", got)
	}
}

func TestTrayContributionTextAndLength(t *testing.T) {
	cfg := configuredConfig()
	st := Status{
		Connected:  true,
		LastReport: testNow.Add(-12 * time.Second),
		SpoolCount: 3,
	}
	_, tip := TraySummary(LangZH, cfg, st, testNow)
	if strings.Contains(tip, "判断贡献") {
		t.Fatalf("unfetched contribution must not appear as participation: %q", tip)
	}

	st.Contribution = testContribution(1, "primary_state")
	state, tip := TraySummary(LangEN, cfg, st, testNow)
	if state != TrayOK || !strings.Contains(tip, "Weight: 100%") {
		t.Fatalf("tray contribution missing: state=%v tip=%q", state, tip)
	}
	if n := len(utf16.Encode([]rune(tip))); n >= 128 {
		t.Fatalf("tooltip uses %d UTF-16 units, over Windows 128 limit: %q", n, tip)
	}

	st.Contribution = testContribution(0, "stale_signal")
	_, tip = TraySummary(LangZH, cfg, st, testNow)
	if !strings.Contains(tip, "权重：0，未参与") {
		t.Fatalf("zero contribution tray text missing: %q", tip)
	}
}

func TestContributionTextRenderedInSettingsPanel(t *testing.T) {
	f := newFixture(t, config.Overrides{})
	f.status.st = Status{
		Connected:    true,
		LastReport:   testNow.Add(-5 * time.Second),
		Contribution: testContribution(1, "primary_state"),
	}
	tt := f.render(t)
	if !tt.HasText("本机参与判断 · 权重 100% · 决定当前状态") {
		t.Fatalf("settings panel did not render contribution text: %q", tt.Texts())
	}
}
