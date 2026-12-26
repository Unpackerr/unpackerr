import { render, screen } from '@testing-library/svelte'
import { describe, expect, it } from 'vitest'
import Translate from './Translate.svelte'

describe('Translate', () => {
  it('renders interpolated markup as text', () => {
    const path = '<img src=x onerror=alert(1)>'
    const { container } = render(Translate, {
      props: { id: 'FileBrowser.Selected', path },
    })

    expect(container.querySelector('img')).toBeNull()
    expect(container.querySelector('code')?.textContent).toBe(path)
    expect(screen.getByText(/Selected:/).textContent).toContain(path)
  })

  it('keeps numbers as numbers for interpolation', () => {
    render(Translate, {
      props: { id: 'FileBrowser.Folders', count: 2 },
    })

    expect(screen.getByText('Folders: 2')).toBeTruthy()
  })
})
