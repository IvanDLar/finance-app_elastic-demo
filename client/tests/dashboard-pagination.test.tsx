import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import Home from '../app/page';
import { apiFetch } from '../app/telemetry';

vi.mock('../app/telemetry', () => ({ apiFetch: vi.fn() }));
vi.mock('../app/Components/SpendingGraph/SpendingGraph', () => ({ default: () => null }));
vi.mock('../app/Components/TransactionsInsights', () => ({ default: () => null }));
vi.mock('../app/Components/DateControls', () => ({
  MonthPicker: () => null,
  TransactionDatePicker: () => null,
}));

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.resetAllMocks();
});

test('paginates in server order and saves the account preference from Profile', async () => {
  localStorage.setItem('coinleaf-demo-user', 'alex');
  const rows = Array.from({ length: 12 }, (_, i) => ({
    id: String(i), user_id: 'alex', description: 'Expense ' + (i + 1),
    payee: 'Market', amount: '-1.00', currency: 'USD', category: 'Groceries',
    transaction_date: '2026-12-' + String(i + 1).padStart(2, '0'),
  }));

  vi.mocked(apiFetch).mockImplementation(async (path, init) => {
    if (path === '/users') return [{ id: 'alex', display_name: 'Alex', email: 'alex@example.test' }];
    if (path === '/shared-spaces') return [];
    if (path === '/notifications') return { unread_count: 0, items: [] };
    expect(new Headers(init?.headers).get('X-Demo-User-ID')).toBe('alex');
    if (path === '/me/preferences') {
      if (init?.method === 'PATCH') {
        expect(JSON.parse(String(init.body))).toEqual({ recent_page_size: 5 });
        return { recent_page_size: 5 };
      }
      return { recent_page_size: 10 };
    }
    if (path !== '/transactions/query') throw new Error('Unexpected request to ' + path);
    const query = JSON.parse(String(init?.body));
    expect(query).toMatchObject({ sort: 'date', direction: 'asc' });
    return {
      items: rows.slice((query.page - 1) * query.page_size, query.page * query.page_size),
      page: query.page, total: rows.length, period_count: rows.length,
      total_income: '0.00', total_expenses: '12.00', income_count: 0, expense_count: 12,
      currencies: ['USD'], expenses_by_category: [{ category: 'Groceries', amount: '12.00' }],
    };
  });

  render(<Home />);
  const pageNav = await screen.findByRole('navigation', { name: 'Recent transaction pages' });
  await screen.findByRole('button', { name: 'View transaction Expense 10' });
  expect(screen.getAllByRole('button', { name: /View transaction/ })[0].getAttribute('aria-label')).toBe('View transaction Expense 1');
  fireEvent.click(within(pageNav).getByRole('button', { name: 'Next' }));
  await screen.findByRole('button', { name: 'View transaction Expense 12' });
  expect(screen.getAllByRole('button', { name: /View transaction/ })).toHaveLength(2);

  fireEvent.click(screen.getAllByRole('button', { name: 'Profile' })[0]);
  fireEvent.click(screen.getByRole('button', { name: 'Preferences' }));
  fireEvent.change(await screen.findByLabelText('Recent transactions per page'), { target: { value: '5' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save preferences' }));
  await screen.findByRole('status', { name: '' });
  await screen.findByText('Preferences saved.');
  fireEvent.click(screen.getByRole('button', { name: 'Hi, Alex' }));
  await waitFor(() => expect(screen.getAllByRole('button', { name: /View transaction/ })).toHaveLength(5));
  expect(screen.getByText(/Page 1 of 3/)).toBeTruthy();
});
