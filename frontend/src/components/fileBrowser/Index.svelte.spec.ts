import { fireEvent, render, screen, waitFor } from '@testing-library/svelte'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const hostile = '<img src=x onerror=alert(1)>'
const hostilePath = '/downloads/' + hostile

const api = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
}))

vi.mock('../../lib/api', () => ({
  api,
}))

vi.mock('../../lib/auth.svelte', () => ({
  has: () => true,
}))

import Index from './Index.svelte'

describe('file browser', () => {
  beforeEach(() => {
    api.get.mockReset()
    api.post.mockReset()
    api.get.mockResolvedValue({
      ok: true,
      body: {
        path: hostilePath,
        files: [],
        dirs: [],
        sep: '/',
        mom: '/downloads',
        error: '',
      },
    })
  })

  it('shows a folder name as text in the picker sinks', async () => {
    const { container } = render(Index, {
      props: {
        value: hostilePath,
        close: () => {},
        dir: true,
      },
    })

    await waitFor(() => {
      expect(screen.getByText(/Selected:/).textContent).toContain(hostile)
    })

    expect(container.querySelector('img')).toBeNull()
    expect(document.body.querySelector('img')).toBeNull()

    const pathBox = screen.getAllByRole('textbox')[0]
    await fireEvent.input(pathBox, { target: { value: hostilePath + '/next' } })

    const select = document.getElementById('c1-select')
    expect(select).toBeTruthy()
    await fireEvent.mouseEnter(select as HTMLElement)
    await fireEvent.focus(select as HTMLElement)

    await waitFor(() => {
      expect(document.body.textContent).toContain('Select path:')
    })
    expect(document.body.querySelector('img')).toBeNull()
    expect(document.body.textContent).toContain(hostile)

    await fireEvent.click(screen.getByRole('button', { name: 'Create folder' }))

    await waitFor(() => {
      expect(screen.getByText(/The folder will be created in:/).textContent).toContain(
        hostile,
      )
    })
    expect(document.body.querySelector('img')).toBeNull()
  })
})
