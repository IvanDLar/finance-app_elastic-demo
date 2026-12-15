import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import SharedSpaces, { NotificationBell } from '../app/Components/SharedSpaces';
import { apiFetch } from '../app/telemetry';

vi.mock('../app/telemetry', () => ({ apiFetch: vi.fn() }));
vi.mock('../app/Components/SharedActivity', () => ({ default: () => null }));

const api = vi.mocked(apiFetch);
const users = [
  { id: 'alex', display_name: 'Alex', email: 'alex@example.test' },
  { id: 'blair', display_name: 'Blair', email: 'blair@example.test' },
];
const space = {
  id: 'home', name: 'Home', owner_id: 'alex', member_id: null,
  pending_invitation_id: null, pending_invitee_id: null,
};

afterEach(() => {
  cleanup();
  vi.resetAllMocks();
});

test('an uncertain create result can be retried without duplicating the space', async () => {
  const keys: string[] = [];
  api.mockImplementation(async (path, init) => {
    expect(new Headers(init?.headers).get('X-Demo-User-ID')).toBe('alex');
    if (path === '/shared-spaces' && init?.method === 'POST') {
      keys.push(JSON.parse(String(init.body)).request_id);
      if (keys.length === 1) throw new Error('Connection lost');
      return space;
    }
    return keys.length ? [space] : [];
  });
  render(<SharedSpaces userId="alex" users={users} onExit={vi.fn()} onAdd={vi.fn()} onEdit={vi.fn()} />);
  fireEvent.change(screen.getByLabelText('Create a space'), { target: { value: 'Home' } });
  const submit = screen.getByRole('button', { name: 'Create' });
  fireEvent.click(submit);
  await screen.findByText('Connection lost');
  fireEvent.click(submit);
  await screen.findByText('Invite someone');
  expect(keys).toHaveLength(2);
  expect(keys[0]).toBeTruthy();
  expect(keys[1]).toBe(keys[0]);
});

test('switching spaces clears the invite address and prior-history confirmation', async () => {
  api.mockResolvedValue([space, { ...space, id: 'trip', name: 'Trip' }]);
  render(<SharedSpaces userId="alex" users={users} onExit={vi.fn()} onAdd={vi.fn()} onEdit={vi.fn()} />);
  fireEvent.click(await screen.findByRole('button', { name: /Home/ }));
  fireEvent.change(screen.getByLabelText('Email address'), { target: { value: users[1].email } });
  fireEvent.click(screen.getByRole('checkbox'));
  fireEvent.click(screen.getByRole('button', { name: /Trip/ }));
  expect((screen.getByLabelText('Email address') as HTMLInputElement).value).toBe('');
  expect((screen.getByRole('checkbox') as HTMLInputElement).checked).toBe(false);
  expect((screen.getByRole('button', { name: 'Send invitation' }) as HTMLButtonElement).disabled).toBe(true);
});

test('reading an invitation keeps its actions available until acceptance', async () => {
  let read = false;
  let accepted = false;
  api.mockImplementation(async (path, init) => {
    expect(new Headers(init?.headers).get('X-Demo-User-ID')).toBe('blair');
    if (path === '/notifications/n/read') read = true;
    if (path === '/invitations/i/accept') accepted = true;
    return {
      unread_count: read || accepted ? 0 : 1,
      items: accepted ? [] : [{
        id: 'n', invitation_id: 'i', kind: 'invitation', actor_id: 'alex',
        space_name: 'Home', space_id: 'home', read_at: read ? '2026-12-01' : null,
      }],
    };
  });
  render(<NotificationBell userId="blair" users={users} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Notifications, 1 unread' }));
  fireEvent.click(await screen.findByRole('button', { name: /Invitation to Home/ }));
  await screen.findByRole('button', { name: 'Notifications, 0 unread' });
  expect(read).toBe(true);
  fireEvent.click(screen.getByRole('button', { name: 'Accept' }));
  await waitFor(() => expect(screen.queryByText('Decline')).toBeNull());
  expect(accepted).toBe(true);
});

test('a comment alert opens the matching space and transaction after marking it read', async () => {
  const open = vi.fn();
  api.mockResolvedValue({
    unread_count: 1,
    items: [{
      id: 'notice', kind: 'comment', actor_id: 'alex', space_name: 'Home',
      space_id: 'home', transaction_id: 'receipt', read_at: null,
    }],
  });
  render(<NotificationBell userId="blair" users={users} onOpenComment={open} />);
  fireEvent.click(await screen.findByRole('button', { name: 'Notifications, 1 unread' }));
  fireEvent.click(await screen.findByRole('button', { name: /Alex.*Home/i }));
  await waitFor(() => expect(open).toHaveBeenCalledWith('home', 'receipt'));
  expect(api.mock.calls.some(([path, init]) =>
    path === '/notifications/notice/read' && init?.method === 'POST')).toBe(true);
  expect(screen.queryByRole('button', { name: 'Close notifications' })).toBeNull();
});
