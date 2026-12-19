export const ROUTE_LABELS = {
  painel: 'Painel',
  documentos: 'Documentos',
  caixas: 'Caixas de e-mail',
  auditoria: 'Auditoria',
  usuarios: 'Usuários',
} as const

export type Route = keyof typeof ROUTE_LABELS

export interface Location {
  route: Route
  params: URLSearchParams
}

export function parseHash(): Location {
  const [path, query] = window.location.hash.replace(/^#\/?/, '').split('?')
  const route = (path in ROUTE_LABELS ? path : 'painel') as Route
  return { route, params: new URLSearchParams(query) }
}

export function href(route: Route, params?: Record<string, string>) {
  const q = params ? new URLSearchParams(params).toString() : ''
  return `#/${route}${q ? `?${q}` : ''}`
}

export function navigate(route: Route, params?: Record<string, string>) {
  window.location.hash = href(route, params).slice(1)
}
