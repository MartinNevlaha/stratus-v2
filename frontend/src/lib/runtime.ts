export const isDashboardOnly = (search: string): boolean => new URLSearchParams(search).get('view') === 'dashboard'
