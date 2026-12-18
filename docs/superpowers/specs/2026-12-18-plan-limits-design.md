# Plan limits in the dashboard — design

## Intent

The user asked to show Claude's overall usage in the Stratus window the way the claude.ai
Usage page shows it: how much of the subscription's limits is spent and when each resets.
The user did not say why; the calls below are mine, made under the user's `/goal` to finish
without stopping for questions.

## Source

Claude Code sends a `statusLine` command `rate_limits.five_hour` and `rate_limits.seven_day`,
each `{used_percentage (0–100), resets_at (Unix seconds)}`, for Pro, Max and Ultra
subscribers, after the first API response; either window may be absent
(code.claude.com/docs/en/statusline). Every project runs `stratus statusline`, which already
reads `five_hour` for the terminal status line. Nothing documented gives the per-model weekly
limits or extra usage that the Usage page also shows, so they are out of scope.

## Approaches

1. **Statusline writes a shared file, every server reads it** (picked). The limits belong to
   the account, not the project; `data_dir` (`~/.stratus/data`) is shared by all projects, so
   one file there is seen by every project's dashboard, whichever project's session sent it.
2. Statusline posts to its project's server, which keeps it in its database: the other
   projects' dashboards would show nothing or stale numbers for the same account.
3. Call the endpoint `/usage` uses: undocumented for third parties, needs the OAuth token.

## Design

- `planusage` package: `Window{UsedPercentage, ResetsAt float64}`, `Usage{FiveHour, SevenDay
  *Window; UpdatedAt time.Time}`, `Save(dir, Usage)` (atomic: temp file + rename) and
  `Load(dir)` (no file → zero `Usage`, no error). File `<data_dir>/plan_usage.json`.
- `stratus statusline`: when either window is present, merges it into the saved file and
  writes only when a figure changed. Every open session reports the figures of its own last
  API response and `stratus init` sets `refreshInterval: 5`, so an idle session repeats old
  figures: per window the later `resets_at` wins, within the same window the higher percent
  (use only grows), and an absent window keeps the saved one. `updated_at` is when a figure
  last changed. A failed save goes to stderr; the status line still prints.
- `GET /api/plan-usage` returns the file as JSON (`five_hour`, `seven_day`: object or null,
  `updated_at`: time or null).
- Tím page, panel „Limity predplatného Claude“ above „Spotreba za 30 dní“: one row per
  window (Aktuálna relácia (5 h), Týždeň (všetky modely)) with a bar, the percent and when it
  resets (under a day: „o 2 h 13 min“; later: weekday and time), plus when the numbers came.
  Colours as in the terminal status line: from 70 % yellow, from 90 % red. A window whose
  reset time has passed shows that it was reset instead of the old percent. Without data the
  panel says when numbers appear. The panel reloads every minute; a failed reload keeps the
  figures it showed and says the reload failed.

## Non-goals

Per-model weekly limits, extra usage, history, alerts, changing role models by usage.
