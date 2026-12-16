import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import Home from '../app/page';
import SharedActivity from '../app/Components/SharedActivity';
import { apiFetch } from '../app/telemetry';

vi.mock('../app/telemetry', () => ({ apiFetch: vi.fn() }));
vi.mock('../app/Components/SpendingGraph/SpendingGraph', () => ({ default: () => null }));
vi.mock('../app/Components/DateControls', () => ({
  MonthPicker: () => null,
  TransactionDatePicker: () => null,
}));

const api = vi.mocked(apiFetch);
const directory = [
  { id: 'alex', display_name: 'Alex', email: 'alex@example.test' },
  { id: 'blair', display_name: 'Blair', email: 'blair@example.test' },
];
const home = {
  id: 'family', name: 'Family', owner_id: 'alex', member_id: 'blair',
  pending_invitation_id: null, pending_invitee_id: null,
};
const ledger = '/shared-spaces/family/transactions';
const row = {
  id: 'food', user_id: 'alex', description: 'Groceries', payee: 'Market',
  amount: '-24.90', currency: 'USD', category: 'Groceries',
  transaction_date: new Date().toLocaleDateString('en-CA'),
};

function signIn(actor: string) {
  localStorage.setItem('coinleaf-demo-user', actor);
  api.mockImplementation(async (path, init) => {
    if (path === '/users') return directory;
    if (path === '/me/preferences') return { recent_page_size: 10 };
    if (path === '/transactions/query') return { items: [], currencies: ['USD'], page: 1, page_size: 10, total: 0, total_income: '0', total_expenses: '0', expenses_by_category: [], period_count: 0, income_count: 0, expense_count: 0 };
    if (path === '/notifications') return { items: [], unread_count: 0 };
    if (path === '/shared-spaces') return [home];
    if (path === '/shared-spaces/family') return home;
    if (path === ledger) return init?.method === 'POST' ? row : [row];
    if (path === ledger + '/food') return row;
    if (path === ledger + '/food/comments') return [];
    throw new Error('Unexpected request to ' + path);
  });
  render(<Home />);
}

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.resetAllMocks();
});

test('the personal form defaults to personal and can send a single entry to a shared space', async () => {
  signIn('alex');
  fireEvent.click(await screen.findByRole('button', { name: 'Add Transaction' }));
  const destination = await screen.findByRole('combobox', { name: /Shared destination/i });
  await screen.findByRole('option', { name: 'Family' });
  expect((destination as HTMLSelectElement).selectedOptions[0].textContent).toMatch(/personal/i);
  fireEvent.change(destination, { target: { value: 'family' } });
  fireEvent.change(screen.getByLabelText('Title'), { target: { value: 'Groceries' } });
  fireEvent.change(screen.getByLabelText('Amount'), { target: { value: '24.90' } });
  fireEvent.click(screen.getByRole('button', { name: 'Save transaction' }));
  await waitFor(() => expect(api.mock.calls.some(([path, init]) => path === ledger && init?.method === 'POST')).toBe(true));
  const creates = api.mock.calls.filter(([path, init]) => path === ledger && init?.method === 'POST');
  expect(creates).toHaveLength(1);
  const [path, init] = creates[0];
  expect(path).toBe(ledger);
  expect(new Headers(init?.headers).get('X-Demo-User-ID')).toBe('alex');
  const saved = JSON.parse(String(init?.body));
  expect(saved).toMatchObject({ amount: '-24.90', description: 'Groceries', request_id: expect.any(String) });
  expect(saved).not.toHaveProperty('user_id');
});

test.each(['alex', 'blair'])('%s can comment, with editing limited to the author', async actor => {
  const edit = vi.fn();
  api.mockImplementation(async (path, init) => {
    if (path === ledger) return [row];
    if (path === ledger + '/food') return row;
    if (path === ledger + '/food/comments') {
      if (init?.method === 'POST') {
        return { id: 'note', user_id: actor, body: 'Receipt?', created_at: new Date().toISOString() };
      }
      return [];
    }
    throw new Error('Unexpected request to ' + path);
  });
  render(<SharedActivity userId={actor} space={home} users={directory}
    initialTransactionId="food" onAdd={vi.fn()} onEdit={edit} />);
  const note = await screen.findByRole('textbox', { name: /Add a note/i });
  const editButton = screen.queryByRole('button', { name: /Edit transaction/i });
  const deleteButton = screen.queryByRole('button', { name: /Delete transaction/i });
  if (actor === row.user_id) {
    expect(editButton).not.toBeNull();
    expect(deleteButton).not.toBeNull();
    fireEvent.click(editButton!);
    expect(edit).toHaveBeenCalledWith(row, home.id);
  } else {
    expect(editButton).toBeNull();
    expect(deleteButton).toBeNull();
  }
  fireEvent.change(note, { target: { value: 'Receipt?' } });
  fireEvent.click(screen.getByRole('button', { name: 'Post note' }));
  await waitFor(() => expect(api.mock.calls.some(([path, init]) =>
    path === ledger + '/food/comments' && init?.method === 'POST' &&
    new Headers(init.headers).get('X-Demo-User-ID') === actor &&
    JSON.parse(String(init.body)).body === 'Receipt?')).toBe(true));
});

test('a link to a deleted transaction shows a recoverable unavailable state', async () => {
  api.mockImplementation(async path => {
    if (path === ledger) return [];
    throw new Error('Request failed (HTTP 404)');
  });
  render(<SharedActivity userId="blair" space={home} users={directory}
    initialTransactionId="food" onAdd={vi.fn()} onEdit={vi.fn()} />);
  await screen.findByText(/unavailable|no longer available|deleted/i);
  expect(screen.queryByRole('button', { name: /Edit transaction/i })).toBeNull();
  expect(screen.queryByRole('textbox', { name: /Add a note/i })).toBeNull();
});

test('currency filters isolate totals and stay selected across refreshes', async () => {
  const other = { ...row, id: 'mx', description: 'Coffee', currency: 'MXN', amount: '-30.00' };
  const previous = { ...row, id: 'old', description: 'Older', transaction_date: '2001-01-02' };
  api.mockResolvedValue([other, row, previous]);
  render(<SharedActivity userId="alex" space={home} users={directory}
    onAdd={vi.fn()} onEdit={vi.fn()} />);
  await screen.findByRole('option', { name: 'MXN' });
  const select = screen.getByRole('combobox', { name: 'Currency' });
  fireEvent.change(select, { target: { value: 'MXN' } });
  await screen.findByText('Coffee');
  expect(screen.queryByText('Groceries')).toBeNull();
  fireEvent.change(select, { target: { value: 'USD' } });
  fireEvent.focus(window);
  await screen.findByText('Groceries');
  expect(screen.queryByText('Coffee')).toBeNull();
  expect(screen.queryByText('Older')).toBeNull();
  expect(screen.getByText('Expenses').parentElement?.textContent).toContain('$24.90');
});

test('returning from a notification thread stays on the list after a refresh', async () => {
  api.mockImplementation(async path => path === ledger ? [row] : []);
  render(<SharedActivity userId="alex" space={home} users={directory}
    initialTransactionId="food" onAdd={vi.fn()} onEdit={vi.fn()} />);
  fireEvent.click(await screen.findByRole('button', { name: /Back to shared activity/i }));
  const before = api.mock.calls.length;
  fireEvent.focus(window);
  await waitFor(() => expect(api.mock.calls.length).toBeGreaterThan(before));
  expect(screen.queryByRole('textbox', { name: /Add a note/i })).toBeNull();
});

test('adding from a space defaults to that space and leaves personal totals separate', async () => {
  signIn('alex');
  await screen.findByText('No transactions this month.');
  expect(screen.getByText('Expense').parentElement?.textContent).toContain('$0.00');
  const [openSpaces] = screen.getAllByRole('button', { name: 'Shared Spending' });
  fireEvent.click(openSpaces);
  await screen.findByText('Groceries');
  expect(screen.getByText('Expenses').parentElement?.textContent).toContain('$24.90');
  fireEvent.click(screen.getByRole('button', { name: 'Add transaction' }));
  const destination = await screen.findByRole('combobox', { name: 'Shared destination' });
  expect((destination as HTMLSelectElement).value).toBe(home.id);
});

test('late responses from the previous account cannot populate the new account', async () => {
  localStorage.setItem('coinleaf-demo-user', 'alex');
  let resolveSpaces!: (spaces: typeof home[]) => void;
  const pendingSpaces = new Promise<typeof home[]>(resolve => { resolveSpaces = resolve; });
  api.mockImplementation(async (path, init) => {
    const actor = new Headers(init?.headers).get('X-Demo-User-ID');
    if (path === '/users') return directory;
    if (path === '/me/preferences') return { recent_page_size: 10 };
    if (path === '/transactions/query') return { items: [], currencies: ['USD'], page: 1, page_size: 10, total: 0, total_income: '0', total_expenses: '0', expenses_by_category: [], period_count: 0, income_count: 0, expense_count: 0 };
    if (path === '/shared-spaces') return actor === 'alex' ? pendingSpaces : [];
    if (path === '/notifications') return { items: [], unread_count: actor === 'alex' ? 3 : 0 };
    throw new Error('Unexpected request to ' + path);
  });
  render(<Home />);
  await screen.findByRole('button', { name: 'Notifications, 3 unread' });
  fireEvent.click(screen.getByRole('button', { name: 'Logout' }));
  fireEvent.change(await screen.findByRole('combobox', { name: /Choose a local user/ }), {
    target: { value: 'blair' },
  });
  fireEvent.click(screen.getByRole('button', { name: 'Continue' }));
  await screen.findByText('Hi, Blair');
  await act(async () => { resolveSpaces([home]); });
  expect(screen.getByRole('button', { name: 'Notifications, 0 unread' })).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Add Transaction' }));
  expect(screen.queryByRole('option', { name: home.name })).toBeNull();
});
