import { createContext, useContext } from 'react'

// Set in the UI kit Compare's Current column: a sketch draws its old look while `useBefore()` is true.
export const Before = createContext(false)

export const useBefore = () => useContext(Before)
