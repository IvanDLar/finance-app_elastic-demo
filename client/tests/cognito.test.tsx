import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import Home from '../app/page';

vi.hoisted(() => { vi.stubEnv('NEXT_PUBLIC_COGNITO_ENABLED', 'true'); });

const profile = { id: 'personal', display_name: 'Ivan', email: 'admin@sample.org' };
const testProfiles = [
  { id: 'alex', display_name: 'Alex Morgan', email: 'alex@example.test' },
  { id: 'blair', display_name: 'Blair Chen', email: 'blair@example.test' },
];
const request = vi.hoisted(() => vi.fn());
vi.mock('../app/telemetry', () => ({ apiFetch: request }));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  request.mockReset();
  localStorage.clear();
});

test('signed-in account opens Home and can enter and leave authorized test profiles', async () => {
  localStorage.setItem('coinleaf-demo-user', 'alex');
  request.mockImplementation(async (path: string) => {
    if (path === '/me') return { profile, test_profiles: testProfiles };
    if (path === '/me/preferences') return { recent_page_size: 10 };
    if (path === '/shared-spaces') return [];
    if (path === '/transactions/query') return {
      items: [], page: 1, total: 0, total_income: '0', total_expenses: '0',
      period_count: 0, currencies: ['USD'], expenses_by_category: [],
    };
    return {};
  });
  render(<Home />);
  await screen.findByRole('button', { name: 'Hi, Ivan' });
  expect(localStorage.getItem('coinleaf-demo-user')).toBeNull();
  expect(screen.queryByRole('combobox', { name: 'Demo profile' })).toBeNull();
  expect(screen.queryByText('Alex Morgan')).toBeNull();
  fireEvent.click(screen.getAllByRole('button', { name: 'Profile' })[0]);
  expect(screen.getByText(profile.email)).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Open Alex Morgan' }));
  await screen.findByText('Testing as Alex Morgan');
  await waitFor(() => expect(request).toHaveBeenCalledWith(
    '/transactions/query',
    expect.objectContaining({ headers: expect.objectContaining({ 'X-Demo-User-ID': 'alex' }) }),
    'transactions.recent',
  ));
  fireEvent.click(screen.getByRole('button', { name: 'Return to my profile' }));
  await screen.findByRole('button', { name: 'Hi, Ivan' });
  expect(screen.queryByText('Testing as Alex Morgan')).toBeNull();
});

test('ordinary accounts have no test profile controls and sign out by POST', async () => {
  request.mockImplementation(async (path: string) => {
    if (path === '/me') return { profile, test_profiles: [] };
    if (path === '/me/preferences') return { recent_page_size: 10 };
    if (path === '/shared-spaces') return [];
    return { items: [], page: 1, total: 0, total_income: '0', total_expenses: '0', period_count: 0, currencies: ['USD'], expenses_by_category: [] };
  });
  const submit = vi.spyOn(HTMLFormElement.prototype, 'submit').mockImplementation(() => {});
  render(<Home />);
  await screen.findByRole('button', { name: 'Hi, Ivan' });
  fireEvent.click(screen.getAllByRole('button', { name: 'Profile' })[0]);
  expect(screen.queryByRole('region', { name: 'Test profiles' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Log out' }));
  expect(submit).toHaveBeenCalledTimes(1);
  const form = submit.mock.contexts[0] as HTMLFormElement;
  expect(form.method).toBe('post');
  expect(form.action).toBe(new URL('/logout', window.location.origin).href);
  form.remove();
});
