import { createContext, useContext } from 'react'
import type { Me } from './api'

export interface Session extends Me {
  isAdmin: boolean
  /** Ends the session on the server and returns to the login screen. */
  signOut: () => void
  /** Reloads the signed-in user, e.g. after they edit their own profile. */
  refresh: () => void
}

export const SessionContext = createContext<Session | null>(null)

export function useSession(): Session {
  const s = useContext(SessionContext)
  if (!s) throw new Error('useSession outside the signed-in app')
  return s
}
