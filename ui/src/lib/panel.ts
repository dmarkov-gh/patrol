import { createContext, useContext } from 'react'

// Set, it stands in for `?wide`: the UI kit draws a column as a panel (true) or as a wide tab (false).
export const PanelContext = createContext<boolean | undefined>(undefined)

// Outside a `?wide` tab the page is a panel, as in the Dock: reading views open as a wide tab through patrol, which
// marks that tab `?wide`; the window's width does not count.
export const usePanel = () => useContext(PanelContext) ?? !new URLSearchParams(location.search).has('wide')
