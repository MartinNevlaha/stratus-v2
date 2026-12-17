// A request to show one terminal, set by anything that wants the user to see it
// (a notification click, a "waiting" badge). TerminalTabs consumes it.
export const terminalFocus = $state<{ id: string | null }>({ id: null })
