import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import Home from '../app/page';

vi.hoisted(() => { vi.stubEnv('NEXT_PUBLIC_COGNITO_ENABLED', 'true'); });

vi.mock('../app/telemetry', () => ({
  apiFetch: async () => [{ id: 'demo', display_name: 'Demo', email: 'demo@example.org' }],
}));

afterEach(() => {
  cleanup();
  vi.unstubAllEnvs();
  vi.restoreAllMocks();
  localStorage.clear();
});

test('Cognito mode distinguishes shared profiles from identity and signs out by POST', async () => {
  const submit = vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(() => {});
  render(<Home />);
  await screen.findByRole('combobox', { name: 'Demo profile' });
  expect(screen.queryByText(/Mock login/)).toBeNull();
  localStorage.setItem('coinleaf-demo-user', 'demo');
  fireEvent.click(screen.getByRole('button', { name: 'Log out' }));
  expect(localStorage.getItem('coinleaf-demo-user')).toBeNull();
  expect(submit).toHaveBeenCalledTimes(1);
  const form = submit.mock.contexts[0] as HTMLFormElement;
  expect(form.method).toBe('post');
  expect(form.action).toBe(new URL('/logout', window.location.origin).href);
  form.remove();
});
