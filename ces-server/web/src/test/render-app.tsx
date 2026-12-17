import { render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { App } from '@/App'
import type { AdminApi } from '@/api/client'

export function renderApp(api: AdminApi, initialPath = '/') {
  const user = userEvent.setup()
  const result = render(
    <MemoryRouter initialEntries={[initialPath]}>
      <App api={api} />
    </MemoryRouter>,
  )
  return { user, ...result }
}
