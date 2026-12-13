import { fireEvent, screen } from '@testing-library/react'
import { expect, vi } from 'vitest'

// Waits for Radix's deferred focus return to the trigger, else it dismisses the next menu.
export async function pickMenu(title: string, name: RegExp | string): Promise<void> {
  const trigger = screen.getByTitle(title)
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false })
  fireEvent.click(await screen.findByRole('menuitemradio', { name }))
  await vi.waitFor(() => expect(screen.queryByRole('menuitemradio')).toBeNull())
  await vi.waitFor(() => expect(document.activeElement).toBe(trigger))
}
