"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import NotificationsNoneIcon from "@mui/icons-material/NotificationsNone";
import { sharedCall as call } from "./sharedApi";
import { sharedRequestId } from "./sharedApi";
import type { SharedTransaction } from "./sharedApi";
import SharedActivity from "./SharedActivity";
import "./shared-spaces.css";

export type SharedSpace = {
  id: string;
  name: string;
  owner_id: string;
  member_id: string | null;
  pending_invitation_id: string | null;
  pending_invitee_id: string | null;
};
type Notice = {
  id: string;
  kind: "invitation" | "comment";
  actor_id: string;
  space_id: string;
  space_name: string;
  invitation_id: string | null;
  transaction_id: string | null;
  read_at: string | null;
  created_at: string;
};
type User = { id: string; display_name: string; email: string };
type Props = {
  userId: string;
  users: User[];
  onExit: () => void;
  initialSpaceId?: string | null;
  initialTransactionId?: string | null;
  onAdd: (spaceId: string) => void;
  onEdit: (transaction: SharedTransaction, spaceId: string) => void;
  onSpacesChange?: (spaces: SharedSpace[]) => void;
};
const requestId = sharedRequestId;

export function NotificationBell({
  userId,
  users,
  onOpenComment,
}: {
  userId: string;
  users: User[];
  onOpenComment?: (spaceId: string, transactionId: string) => void;
}) {
  const [items, setItems] = useState<Notice[]>([]);
  const [count, setCount] = useState(0);
  const [open, setOpen] = useState(false);
  const [error, setError] = useState("");
  const seq = useRef(0);
  const session = useRef(0);
  const readPending = useRef(new Set<string>());
  const refresh = useCallback(async () => {
    const f = ++seq.current,
      s = session.current;
    try {
      const n = await call(userId, "/notifications", {}, "notifications.list");
      if (s === session.current && f === seq.current) {
        setItems(n?.items || []);
        setCount(n?.unread_count || 0);
        setError("");
      }
    } catch (e) {
      if (s === session.current && f === seq.current)
        setError(
          e instanceof Error ? e.message : "Unable to load notifications",
        );
    }
  }, [userId]);
  useEffect(() => {
    session.current++;
    seq.current++;
    void refresh();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void refresh();
    }, 15000);
    const focus = () => void refresh();
    window.addEventListener("focus", focus);
    return () => {
      session.current++;
      seq.current++;
      window.clearInterval(timer);
      window.removeEventListener("focus", focus);
    };
  }, [refresh, userId]);
  async function act(path: string) {
    const s = session.current;
    try {
      await call(
        userId,
        path,
        { method: "POST" },
        "notifications.invitation.action",
      );
      if (s === session.current) {
        window.dispatchEvent(new Event("sharedspaces:refresh"));
        await refresh();
      }
    } catch (e) {
      if (s === session.current)
        setError(
          e instanceof Error ? e.message : "Unable to update invitation",
        );
    }
  }
  async function read(n: Notice) {
    if (n.read_at || readPending.current.has(n.id)) return;
    const s = session.current;
    readPending.current.add(n.id);
    try {
      await call(
        userId,
        `/notifications/${encodeURIComponent(n.id)}/read`,
        { method: "POST" },
        "notifications.read",
      );
      if (s === session.current) {
        await refresh();
      }
    } catch (e) {
      if (s === session.current)
        setError(
          e instanceof Error ? e.message : "Unable to mark notification read",
        );
    } finally {
      readPending.current.delete(n.id);
    }
  }
  async function openNotice(n: Notice) {
    const s = session.current;
    await read(n);
    if (s === session.current && n.kind === "comment" && n.transaction_id) {
      setOpen(false);
      onOpenComment?.(n.space_id, n.transaction_id);
    }
  }
  const actor = (id: string) =>
    users.find((u) => u.id === id)?.display_name || "A member";
  return (
    <div className="nav-notifications">
      <button
        type="button"
        className="nav-notification-button"
        aria-label={`Notifications, ${count} unread`}
        aria-expanded={open}
        onClick={() => {
          setOpen((x) => !x);
          void refresh();
        }}
      >
        <NotificationsNoneIcon />
        {count > 0 && <span>{count > 99 ? "99+" : count}</span>}
      </button>
      {open && (
        <div
          className="notification-popover nav-popover"
          aria-label="Notifications"
        >
          <div className="notification-top">
            <h2>Notifications</h2>
            <button
              type="button"
              aria-label="Close notifications"
              onClick={() => setOpen(false)}
            >
              ×
            </button>
          </div>
          {error && (
            <p className="shared-error" role="alert">
              {error}
            </p>
          )}
          {items.length === 0 ? (
            <p className="notification-empty">You’re all caught up.</p>
          ) : (
            items.map((n) => (
              <article
                key={n.id}
                className={`notification-item ${n.read_at ? "" : "unread"}`}
              >
                <button
                  type="button"
                  className="notification-copy"
                  onClick={() => void openNotice(n)}
                >
                  <strong>
                    {n.kind === "invitation"
                      ? `Invitation to ${n.space_name}`
                      : `${actor(n.actor_id)} added a note in ${n.space_name}`}
                  </strong>
                  <small>
                    {n.kind === "invitation"
                      ? `${actor(n.actor_id)} invited you to share this space.`
                      : "Open the transaction and its notes."}
                  </small>
                </button>
                {n.kind === "invitation" && n.invitation_id && (
                  <div className="notification-actions">
                    <button
                      type="button"
                      onClick={() =>
                        void act(
                          `/invitations/${encodeURIComponent(n.invitation_id!)}/accept`,
                        )
                      }
                    >
                      Accept
                    </button>
                    <button
                      type="button"
                      className="decline"
                      onClick={() =>
                        void act(
                          `/invitations/${encodeURIComponent(n.invitation_id!)}/decline`,
                        )
                      }
                    >
                      Decline
                    </button>
                  </div>
                )}
              </article>
            ))
          )}
        </div>
      )}
    </div>
  );
}

export default function SharedSpaces({
  userId,
  users,
  onExit,
  initialSpaceId,
  initialTransactionId,
  onAdd,
  onEdit,
  onSpacesChange,
}: Props) {
  const [spaces, setSpaces] = useState<SharedSpace[]>([]);
  const [selected, setSelected] = useState<SharedSpace | null>(null);
  const [deepLinkTransaction, setDeepLinkTransaction] = useState(initialTransactionId || null);
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [disclosure, setDisclosure] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const fetchSeq = useRef(0);
  const session = useRef(0);
  const selectionSeq = useRef(0);
  const initialSpaceChecked = useRef(false);
  const createAttempt = useRef<{ payload: string; id: string } | null>(null);
  const inviteAttempt = useRef<{ payload: string; id: string } | null>(null);
  const load = useCallback(async () => {
    const f = ++fetchSeq.current;
    const s = session.current;
    try {
      const spacesData = await call(
        userId,
        "/shared-spaces",
        {},
        "shared-spaces.list",
      );
      if (s !== session.current || f !== fetchSeq.current) return;
      setSpaces(spacesData || []);
      onSpacesChange?.(spacesData || []);
      if (initialSpaceId && !initialSpaceChecked.current) {
        initialSpaceChecked.current = true;
        if (!spacesData?.some((x: SharedSpace) => x.id === initialSpaceId))
          setError("This shared space is no longer available.");
      }
      setSelected((old) => {
        const preferred = initialSpaceId
          ? spacesData?.find((x: SharedSpace) => x.id === initialSpaceId)
          : null;
        return (
          (old && spacesData?.some((x: SharedSpace) => x.id === old.id)
            ? spacesData.find((x: SharedSpace) => x.id === old.id)
            : preferred || (initialSpaceId ? null : spacesData?.[0]) || null)
        );
      });
    } catch (e) {
      if (s === session.current && f === fetchSeq.current)
        setError(
          e instanceof Error ? e.message : "Unable to load shared spaces",
        );
    }
  }, [userId, initialSpaceId, onSpacesChange]);
  useEffect(() => {
    session.current++;
    fetchSeq.current++;
    setSelected(null);
    setSpaces([]);
    void load();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 15000);
    const focus = () => void load();
    const decision = () => void load();
    window.addEventListener("focus", focus);
    window.addEventListener("sharedspaces:refresh", decision);
    return () => {
      session.current++;
      fetchSeq.current++;
      window.clearInterval(timer);
      window.removeEventListener("focus", focus);
      window.removeEventListener("sharedspaces:refresh", decision);
    };
  }, [load, userId]);
  async function create(e: React.FormEvent) {
    e.preventDefault();
    const clean = name.trim();
    if (!clean || clean.length > 80) return;
    setBusy(true);
    setError("");
    const s = session.current;
    const selection = selectionSeq.current;
    const payload = `${userId}:${clean}`;
    if (createAttempt.current?.payload !== payload)
      createAttempt.current = { payload, id: requestId() };
    try {
      const created = await call(
        userId,
        "/shared-spaces",
        {
          method: "POST",
          body: JSON.stringify({
            name: clean,
            request_id: createAttempt.current.id,
          }),
        },
        "shared-spaces.create",
      );
      if (s === session.current) {
        createAttempt.current = null;
        setName("");
        const updated = [created as SharedSpace, ...spaces.filter((space) => space.id !== created.id)];
        setSpaces(updated);
        onSpacesChange?.(updated);
        await load();
        if (s === session.current && selection === selectionSeq.current) {
          inviteAttempt.current = null;
          setEmail("");
          setDisclosure(false);
          setSelected(created);
        }
      }
    } catch (e) {
      if (s === session.current)
        setError(e instanceof Error ? e.message : "Unable to create space");
    } finally {
      if (s === session.current) setBusy(false);
    }
  }
  async function invite(e: React.FormEvent) {
    e.preventDefault();
    if (!selected || !disclosure) return;
    setBusy(true);
    setError("");
    const s = session.current;
    const selection = selectionSeq.current;
    const payload = `${userId}:${selected.id}:${email.trim().toLowerCase()}`;
    if (inviteAttempt.current?.payload !== payload)
      inviteAttempt.current = { payload, id: requestId() };
    try {
      await call(
        userId,
        `/shared-spaces/${encodeURIComponent(selected.id)}/invitations`,
        {
          method: "POST",
          body: JSON.stringify({
            email: email.trim(),
            request_id: inviteAttempt.current.id,
          }),
        },
        "shared-spaces.invite",
      );
      if (s === session.current && selection === selectionSeq.current) {
        inviteAttempt.current = null;
        setEmail("");
        setDisclosure(false);
        await load();
      }
    } catch (e) {
      if (s === session.current && selection === selectionSeq.current)
        setError(e instanceof Error ? e.message : "Unable to send invitation");
    } finally {
      if (s === session.current) setBusy(false);
    }
  }
  async function action(path: string) {
    setBusy(true);
    setError("");
    const s = session.current;
    try {
      await call(
        userId,
        path,
        { method: "POST" },
        "shared-spaces.invitation.action",
      );
      if (s === session.current) {
        await load();
      }
    } catch (e) {
      if (s === session.current)
        setError(
          e instanceof Error ? e.message : "Unable to update invitation",
        );
    } finally {
      if (s === session.current) setBusy(false);
    }
  }
  const byId = (id: string | null) => users.find((u) => u.id === id);
  return (
    <section className="shared-shell" aria-label="Shared spaces">
      <header className="shared-header">
        <div>
          <h1>Shared spaces</h1>
        </div>
        <div className="shared-tools">
          <button type="button" className="shared-private" onClick={onExit}>
            Personal dashboard
          </button>
        </div>
      </header>
      {error && (
        <p role="alert" className="shared-error">
          {error}
        </p>
      )}
      <div className="shared-layout">
        <aside className="shared-sidebar">
          <div className="shared-list-heading">
            <h2>Your spaces</h2>
          </div>
          {spaces.length ? (
            <div className="shared-space-list">
              {spaces.map((s) => (
                <button
                  type="button"
                  key={s.id}
                  className={`shared-space-option ${selected?.id === s.id ? "active" : ""}`}
                  aria-pressed={selected?.id === s.id}
                  onClick={() => {
                    selectionSeq.current++;
                    setError("");
                    setDeepLinkTransaction(null);
                    inviteAttempt.current = null;
                    setEmail("");
                    setDisclosure(false);
                    setSelected(s);
                  }}
                >
                  <span className="shared-avatar" aria-hidden="true">
                    {s.name.slice(0, 1).toUpperCase()}
                  </span>
                  <span>
                    <strong>{s.name}</strong>
                    <small>
                      {s.owner_id === userId
                        ? "You own this space"
                        : `Shared by ${byId(s.owner_id)?.display_name || "a member"}`}
                    </small>
                  </span>
                </button>
              ))}
            </div>
          ) : (
            <p className="shared-no-spaces">
              Your shared spaces will appear here.
            </p>
          )}
          <form className="shared-create" onSubmit={create}>
            <label htmlFor="space-name">Create a space</label>
            <div>
              <input
                id="space-name"
                value={name}
                maxLength={80}
                placeholder="e.g. Home"
                onChange={(e) => {
                  createAttempt.current = null;
                  setName(e.target.value);
                }}
                required
              />
              <button type="submit" disabled={busy || !name.trim()}>
                Create
              </button>
            </div>
            <small>Choose a name up to 80 characters.</small>
          </form>
        </aside>
        <main className="shared-content">
          {selected ? (
            <>
              <div className="shared-space-title">
                <span className="shared-avatar large" aria-hidden="true">
                  {selected.name.slice(0, 1).toUpperCase()}
                </span>
                <div>
                  <h2>{selected.name}</h2>
                </div>
              </div>
              <section className="shared-members">
                <div>
                  <h3>People in this space</h3>
                  <p>
                    Spaces are limited to two people: you and one invited
                    member.
                  </p>
                </div>
                <div className="member-chips">
                  <span className="member-chip">
                    {byId(selected.owner_id)?.display_name || "Space owner"}{" "}
                    <small>Owner</small>
                  </span>
                  {selected.member_id ? (
                    <span className="member-chip">
                      {byId(selected.member_id)?.display_name || "Member"}{" "}
                      <small>Member</small>
                    </span>
                  ) : (
                    <span className="member-chip pending">
                      {selected.pending_invitation_id
                        ? "Invitation pending"
                        : "Ready for an invitation"}
                    </span>
                  )}
                </div>
                {selected.pending_invitation_id &&
                  selected.owner_id === userId && (
                    <div className="pending-invite">
                      <span>
                        Invitation pending for{" "}
                        {byId(selected.pending_invitee_id)?.email ||
                          "the invited person"}
                      </span>
                      <button
                        type="button"
                        disabled={busy}
                        onClick={() =>
                          void action(
                            `/invitations/${encodeURIComponent(selected.pending_invitation_id!)}/cancel`,
                          )
                        }
                      >
                        Cancel invite
                      </button>
                    </div>
                  )}
                {selected.owner_id === userId &&
                  !selected.member_id &&
                  !selected.pending_invitation_id && (
                    <form onSubmit={invite} className="shared-invite">
                      <h3>Invite someone</h3>
                      <label htmlFor="invite-email">Email address</label>
                      <div className="invite-row">
                        <input
                          id="invite-email"
                          type="email"
                          required
                          value={email}
                          onChange={(e) => {
                            inviteAttempt.current = null;
                            setEmail(e.target.value);
                          }}
                          placeholder="name@example.com"
                        />
                        <button type="submit" disabled={busy || !disclosure}>
                          Send invitation
                        </button>
                      </div>
                      <label className="history-disclosure">
                        <input
                          type="checkbox"
                          checked={disclosure}
                          onChange={(e) => setDisclosure(e.target.checked)}
                        />
                        <span>
                          I understand that accepting this invitation gives this
                          person access to the{" "}
                          <strong>full prior transaction history</strong> in
                          this shared space, as well as future activity.
                        </span>
                      </label>
                    </form>
                  )}
              </section>
              <SharedActivity
                key={`${selected.id}:${initialTransactionId || ""}`}
                userId={userId}
                space={selected}
                users={users}
                initialTransactionId={selected.id === initialSpaceId ? deepLinkTransaction : null}
                onAdd={onAdd}
                onEdit={onEdit}
              />
            </>
          ) : (
            <section className="shared-welcome">
              <h2>{spaces.length ? "Select a space" : "Create your first space"}</h2>
              <p>
                {spaces.length
                  ? "Choose a space to see its members and activity."
                  : "Give your space a name, then invite one other account by email."}
              </p>
            </section>
          )}
        </main>
      </div>
    </section>
  );
}
