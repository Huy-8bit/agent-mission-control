package server

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"missioncontrol/providers/contracts"
)

// usage shows the limits of the plan. Times are relative: the bot does not know the time
// zone of the person.
func (b *telegram) usage(ctx context.Context, at int64) error {
	r, err := b.s.planUsage(ctx)
	if err != nil {
		return err
	}
	var t strings.Builder
	t.WriteString("📊 " + strong(b.say("Hạn mức của gói", "Limits of the plan")) + "\n")
	for _, u := range r.Items {
		b.writeUsage(&t, u, time.Now())
	}
	if len(r.Items) == 0 {
		t.WriteString("\n" + b.say("Không biết: chưa máy nào báo có nhà cung cấp.", "Not known: no machine has reported a provider."))
	}
	_, err = b.put(ctx, at, strings.TrimSpace(t.String()), [][]tgButton{{{"🔄 " + b.say("Làm mới", "Refresh"), "G:"}, {"🏠", "m:"}}})
	return err
}

func (b *telegram) writeUsage(t *strings.Builder, u accountUsage, now time.Time) {
	t.WriteString("\n" + strong(u.ProviderName+" · "+u.MachineName) + "\n")
	for _, l := range u.Limits {
		name := b.say("Phiên 5 giờ", "Session of 5 hours")
		switch {
		case l.Kind == "weekly":
			name = b.say("Tuần, mọi model", "Week, all models")
		case l.Kind == "weekly_model" && l.Scope != nil:
			name = b.say("Tuần, %s", "Week, %s", lit(*l.Scope))
		case l.Kind != "session" && l.Scope != nil:
			name = lit(*l.Scope)
		}
		switch {
		case l.WasReset:
			fmt.Fprintf(t, "⚪️ %s: %s\n", name, b.say("đã đặt lại sau lần đọc cuối, chưa biết số mới", "it has reset since the last reading; the new number is not known"))
			continue
		case l.UsedPercent == nil || l.RemainingPercent == nil:
			fmt.Fprintf(t, "⚪️ %s: %s", name, b.say("không rõ", "not known"))
		default:
			icon := "🟢"
			if *l.UsedPercent >= 95 {
				icon = "🔴"
			} else if *l.UsedPercent >= 80 {
				icon = "🟡"
			}
			fmt.Fprintf(t, "%s %s: %s", icon, name, b.say("đã dùng %s, **còn %s**", "%s used, **%s left**", percent(*l.UsedPercent), percent(*l.RemainingPercent)))
		}
		if l.ResetsAt != nil {
			t.WriteString("\n      " + b.say("đặt lại sau %s", "resets in %s", b.until(l.ResetsAt.Sub(now))))
		}
		t.WriteString("\n")
	}
	why := ""
	switch {
	case !u.Supported:
		why = b.say("nhà cung cấp không có cách được hỗ trợ để báo số này", "the provider has no supported way to report it")
	case u.Reason == nil && u.ReadAt == nil:
		why = b.say("chưa đọc được lần nào; collector có thể đang tắt hoặc là bản cũ", "nothing was read yet; the collector may be off or an old version")
	case u.Reason != nil:
		switch *u.Reason {
		case contracts.PlanNotInstalled:
			why = b.say("chưa cài chương trình", "the program is not installed")
		case contracts.PlanOldVersion:
			why = b.say("bản đang cài quá cũ, không báo được", "the installed version is too old to report it")
		case contracts.PlanNoLimits:
			why = b.say("nhà cung cấp trả lời nhưng không có hạn mức, thường do không đăng nhập bằng gói thuê bao", "the provider answered without limits, as without a subscription login")
		default:
			why = b.say("chương trình không trả lời đúng dạng", "the program did not give a usable answer")
		}
	}
	if len(u.Limits) == 0 {
		t.WriteString("⚪️ " + b.say("Không biết còn lại bao nhiêu: %s.", "What is left is not known: %s.", why) + "\n")
	} else {
		if u.ReadAt != nil {
			t.WriteString("🕒 " + b.say("Số do %s báo, đọc cách đây %s", "Reported by %s, read %s ago", lit(u.ProviderName), b.span(now.Sub(*u.ReadAt))) + "\n")
		}
		if u.Stale {
			t.WriteString("⚠️ " + b.say("Số này đã cũ; hiện tại có thể cao hơn.", "This reading is old; the present numbers can be higher.") + "\n")
		}
		if why != "" {
			t.WriteString("⚠️ " + b.say("Lần đọc mới nhất không có số: %s.", "The last try gave nothing: %s.", why) + "\n")
		}
	}
	for i, x := range u.LocalTokens {
		if i == 0 {
			t.WriteString("≈ " + b.say("Ước tính từ log của máy này, không tính cache, không suy ra được phần còn lại:", "Estimate from the logs of this machine, without the cache; it does not say what is left:") + "\n")
		}
		name := b.say("5 giờ", "5 hours")
		if x.Window == "weekly" {
			name = b.say("tuần", "week")
		}
		fmt.Fprintf(t, "      %s: %s\n", name, b.say("%s token vào, %s ra", "%s tokens in, %s out", compact(x.InputTokens), compact(x.OutputTokens)))
	}
}

func percent(n float64) string { return strconv.FormatFloat(math.Round(n*10)/10, 'f', -1, 64) + "%" }

func compact(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%.0fk", float64(n)/1e3)
	}
	return strconv.FormatInt(n, 10)
}

// until is more exact than span, because people plan by it.
func (b *telegram) until(d time.Duration) string {
	m := int(math.Ceil(d.Minutes()))
	switch {
	case m < 60:
		return b.say("%d phút", "%d min", m)
	case m < 24*60:
		return b.say("%d giờ %d phút", "%d h %d min", m/60, m%60)
	}
	return b.say("%d ngày %d giờ", "%d d %d h", m/1440, m%1440/60)
}
