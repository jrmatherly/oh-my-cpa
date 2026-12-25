package repository

import (
	"context"
	"fmt"
	"github.com/oh-my-cpa/oh-my-cpa/internal/usage"
	"testing"
	"time"
)

func TestAgentAggregateBoundedGroupsPreserveTotals(t *testing.T) {
	t.Parallel()
	repo := usageTestRepository(t)
	ctx := context.Background()
	anchor := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	events := []usage.Event{}
	for index := 0; index < 60; index++ {
		event := usageEventAt("default", fmt.Sprintf("group-%d", index), anchor.Add(time.Duration(index)*time.Second), usage.TokenStats{TotalTokens: 10, InputTokens: 7, OutputTokens: 3}, index%2 == 0)
		event.Provider = fmt.Sprintf("provider-%d", index)
		events = append(events, event)
	}
	if _, err := repo.InsertUsageEvents(ctx, events); err != nil {
		t.Fatal(err)
	}
	result, err := repo.AggregateUsage(ctx, UsageEventFilter{InstanceID: "default", FromMS: anchor.UnixMilli(), ToMS: anchor.Add(time.Minute).UnixMilli() - 1}, "provider", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total.Requests != 60 || result.Total.Failures != 30 || result.Total.Tokens != 600 || len(result.Groups) != 50 || !result.HasMore || result.Other == nil || result.Other.Requests != 10 {
		t.Fatalf("aggregate: %+v", result)
	}
	filtered, err := repo.AggregateUsage(ctx, UsageEventFilter{InstanceID: "default", FromMS: anchor.UnixMilli(), ToMS: anchor.Add(time.Minute).UnixMilli() - 1, Result: ResultFailed}, "all", nil)
	if err != nil || filtered.Total.Requests != 30 {
		t.Fatalf("filtered: %+v %v", filtered, err)
	}
	if _, err = repo.AggregateUsage(ctx, UsageEventFilter{}, "model; DROP TABLE usage_events", nil); err == nil {
		t.Fatal("SQL identifier accepted")
	}
}

func TestAgentAggregateBucketsFollowTheWallClockAndKeepTheNewest(t *testing.T) {
	t.Parallel()
	repo := usageTestRepository(t)
	ctx := context.Background()
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, zone)
	events := []usage.Event{}
	for hour := range 130 {
		events = append(events, usageEventAt("default", fmt.Sprintf("hour-%d", hour), start.Add(time.Duration(hour)*time.Hour), usage.TokenStats{TotalTokens: 1}, false))
	}
	if _, err := repo.InsertUsageEvents(ctx, events); err != nil {
		t.Fatal(err)
	}
	filter := UsageEventFilter{InstanceID: "default", FromMS: start.UnixMilli(), ToMS: start.Add(130*time.Hour).UnixMilli() - 1}
	key := func(at time.Time) string { return fmt.Sprint(at.UnixMilli()) }

	hourly, err := repo.AggregateUsage(ctx, filter, "all", &UsageCalendar{Location: zone, Unit: UsageCalendarHour})
	if err != nil {
		t.Fatal(err)
	}
	if len(hourly.Groups) != 120 || !hourly.HasMore || hourly.Groups[0].Key != key(start.Add(10*time.Hour)) || hourly.Groups[119].Key != key(start.Add(129*time.Hour)) {
		t.Fatalf("hourly buckets must keep the newest 120, oldest first: %d buckets, has_more=%t", len(hourly.Groups), hourly.HasMore)
	}
	daily, err := repo.AggregateUsage(ctx, filter, "all", &UsageCalendar{Location: zone, Unit: UsageCalendarDay})
	if err != nil {
		t.Fatal(err)
	}
	if len(daily.Groups) != 6 || daily.Groups[0].Key != key(start) || daily.Groups[0].Requests != 24 {
		t.Fatalf("daily buckets must start at local midnight: %+v", daily.Groups)
	}
}
