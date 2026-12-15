"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { sharedCall, sharedRequestId, type SharedComment, type SharedTransaction } from "./sharedApi";
import type { SharedSpace } from "./SharedSpaces";
import { TransactionAmount, TransactionCards, TransactionIcon } from "./TransactionCards";

type User = { id: string; display_name: string; email: string };
type Props = {
  userId: string;
  space: SharedSpace;
  users: User[];
  initialTransactionId?: string | null;
  onAdd: (spaceId: string) => void;
  onEdit: (transaction: SharedTransaction, spaceId: string) => void;
};
const dateToday = () => {
  const now = new Date();
  return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-${String(now.getDate()).padStart(2, "0")}`;
};
const dateLabel = (value: string) => new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" }).format(new Date(value));

export default function SharedActivity({ userId, space, users, initialTransactionId, onAdd, onEdit }: Props) {
  const [transactions, setTransactions] = useState<SharedTransaction[]>([]);
  const [comments, setComments] = useState<SharedComment[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [month, setMonth] = useState(dateToday().slice(0, 7));
  const [currency, setCurrency] = useState("USD");
  const [body, setBody] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const session = useRef(0);
  const txSequence = useRef(0);
  const commentSequence = useRef(0);
  const commentAttempt = useRef<{ fingerprint: string; id: string } | null>(null);
  const initialTargetApplied = useRef(false);
  const selectedRef = useRef<string | null>(null);
  const base = `/shared-spaces/${encodeURIComponent(space.id)}/transactions`;
  const actor = (id: string) => users.find((u) => u.id === id)?.display_name || "A member";

  const loadTransactions = useCallback(async () => {
    const seq = ++txSequence.current;
    const s = session.current;
    try {
      const rows = await sharedCall(userId, base, {}, "shared-transactions.list") as SharedTransaction[];
      if (s !== session.current || seq !== txSequence.current) return;
      setTransactions(rows || []);
      setLoading(false);
      if (initialTransactionId && !initialTargetApplied.current) {
        initialTargetApplied.current = true;
        if (rows?.some((tx) => tx.id === initialTransactionId)) {
          selectedRef.current = initialTransactionId;
          setSelectedId(initialTransactionId);
        } else {
          setSelectedId(null);
          selectedRef.current = null;
          setError("This transaction is no longer available in this shared space.");
        }
      } else if (selectedRef.current && !rows?.some((tx) => tx.id === selectedRef.current)) {
        selectedRef.current = null;
        setSelectedId(null);
        setComments([]);
        setError("This transaction was deleted or is no longer available.");
      }
    } catch (e) {
      if (s === session.current && seq === txSequence.current) {
        setTransactions([]);
        setLoading(false);
        setError(e instanceof Error ? e.message : "Unable to load shared transactions");
      }
    }
  }, [userId, base, initialTransactionId]);

  const loadComments = useCallback(async (transactionId: string) => {
    const seq = ++commentSequence.current;
    const s = session.current;
    try {
      const data = await sharedCall(userId, `${base}/${encodeURIComponent(transactionId)}/comments`, {}, "shared-comments.list") as SharedComment[];
      if (s === session.current && seq === commentSequence.current && selectedRef.current === transactionId) {
        setComments(data || []);
        setError("");
      }
    } catch (e) {
      if (s === session.current && seq === commentSequence.current && selectedRef.current === transactionId) {
        setComments([]);
        setError(e instanceof Error && e.message.includes("404") ? "This transaction is no longer available. Return to the space activity." : e instanceof Error ? e.message : "Unable to load notes");
        setSelectedId(null);
        selectedRef.current = null;
      }
    }
  }, [userId, base]);

  useEffect(() => {
    session.current++;
    selectedRef.current = null;
    setTransactions([]);
    setComments([]);
    setSelectedId(null);
    setLoading(true);
    void loadTransactions();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void loadTransactions();
        if (selectedRef.current) void loadComments(selectedRef.current);
      }
    }, 15000);
    const focus = () => {
      void loadTransactions();
      if (selectedRef.current) void loadComments(selectedRef.current);
    };
    window.addEventListener("focus", focus);
    return () => {
      session.current++;
      txSequence.current++;
      commentSequence.current++;
      window.clearInterval(timer);
      window.removeEventListener("focus", focus);
    };
  }, [loadTransactions, loadComments]);

  useEffect(() => {
    selectedRef.current = selectedId;
    if (selectedId) void loadComments(selectedId);
    else {
      setComments([]);
      setBody("");
      commentAttempt.current = null;
    }
  }, [selectedId, loadComments]);

  const selected = transactions.find((tx) => tx.id === selectedId) || null;
  const currencies = useMemo(() => Array.from(new Set(["USD", ...transactions.map((tx) => tx.currency)])).sort(), [transactions]);
  const displayed = transactions.filter((tx) => tx.transaction_date.slice(0, 7) === month && tx.currency === currency);
  const income = displayed.filter((tx) => Number(tx.amount) > 0).reduce((sum, tx) => sum + Number(tx.amount), 0);
  const expense = displayed.filter((tx) => Number(tx.amount) < 0).reduce((sum, tx) => sum - Number(tx.amount), 0);

  function openTransaction(tx: SharedTransaction) {
    setError("");
    setSelectedId(tx.id);
    selectedRef.current = tx.id;
  }
  async function remove(tx: SharedTransaction) {
    if (tx.user_id !== userId || !window.confirm("Delete this shared transaction?")) return;
    setBusy(true);
    const s = session.current;
    try {
      await sharedCall(userId, `${base}/${encodeURIComponent(tx.id)}`, { method: "DELETE" }, "shared-transactions.delete");
      if (s === session.current) {
        txSequence.current++;
        selectedRef.current = null;
        setSelectedId(null);
        setComments([]);
        setTransactions((rows) => rows.filter((row) => row.id !== tx.id));
        setError("");
      }
    } catch (e) {
      if (s === session.current) setError(e instanceof Error ? e.message : "Unable to delete transaction");
    } finally {
      if (s === session.current) setBusy(false);
    }
  }
  async function postComment(e: React.FormEvent) {
    e.preventDefault();
    if (!selected || !body.trim() || body.trim().length > 2000) return;
    const clean = body.trim();
    const fingerprint = `${userId}:${space.id}:${selected.id}:${clean}`;
    if (commentAttempt.current?.fingerprint !== fingerprint)
      commentAttempt.current = { fingerprint, id: sharedRequestId() };
    const transactionId = selected.id;
    const s = session.current;
    setBusy(true);
    setError("");
    try {
      await sharedCall(userId, `${base}/${encodeURIComponent(transactionId)}/comments`, {
        method: "POST",
        body: JSON.stringify({ body: clean, request_id: commentAttempt.current.id }),
      }, "shared-comments.create");
      if (s === session.current && selectedRef.current === transactionId) {
        commentAttempt.current = null;
        setBody("");
        await loadComments(transactionId);
      }
    } catch (e) {
      if (s === session.current && selectedRef.current === transactionId)
        setError(e instanceof Error ? e.message : "Unable to post note");
    } finally {
      if (s === session.current) setBusy(false);
    }
  }

  return <section className="shared-activity" aria-label={`${space.name} transactions`}>
    <header className="shared-activity-heading">
      <div><h3>Shared activity</h3><p>Income and spending in {space.name}.</p></div>
      {!selected && <button type="button" className="shared-primary" onClick={() => onAdd(space.id)}>Add transaction</button>}
    </header>
    {error && <p role="alert" className="shared-error">{error}</p>}
    {selected ? <section className="shared-thread" aria-label={`Transaction and notes for ${selected.description}`}>
      <button type="button" className="shared-back" onClick={() => { selectedRef.current = null; setSelectedId(null); setError(""); }}>← Back to shared activity</button>
      <div className="shared-transaction-detail">
        <TransactionIcon category={selected.category}/>
        <div className="shared-tx-heading"><h4>{selected.description}</h4><p>{selected.category} · {selected.transaction_date.slice(0,10)}</p><p>Added by {actor(selected.user_id)}</p></div>
        <TransactionAmount transaction={selected}/>
      </div>
      <dl className="shared-transaction-meta"><div><dt>Payee</dt><dd>{selected.payee || "—"}</dd></div><div><dt>Currency</dt><dd>{selected.currency}</dd></div><div><dt>Transaction date</dt><dd>{selected.transaction_date.slice(0,10)}</dd></div></dl>
      {selected.user_id === userId && <div className="shared-owner-actions"><button type="button" disabled={busy} onClick={() => onEdit(selected, space.id)}>Edit transaction</button><button type="button" className="delete" disabled={busy} onClick={() => void remove(selected)}>Delete transaction</button></div>}
      <div className="shared-notes"><h4>Notes</h4>{comments.length ? <ol>{comments.map((comment) => <li key={comment.id}><p>{comment.body}</p><small>{actor(comment.user_id)} · {dateLabel(comment.created_at)}</small></li>)}</ol> : <p className="shared-no-notes">No notes yet. Add the first one below.</p>}
        <form onSubmit={postComment}><label htmlFor="shared-note">Add a note</label><textarea id="shared-note" rows={3} maxLength={2000} value={body} onChange={(e) => { commentAttempt.current = null; setBody(e.target.value); }} placeholder="Write a note for this space…"/><div className="shared-note-footer"><small>{body.length}/2000</small><button type="submit" className="shared-primary" disabled={busy || !body.trim()}>{busy ? "Posting…" : "Post note"}</button></div></form>
      </div>
    </section> : <>
      <div className="shared-filters"><label>Month<input aria-label="Month" type="month" value={month} onChange={(e) => setMonth(e.target.value)}/></label><label>Currency<select aria-label="Currency" value={currency} onChange={(e) => setCurrency(e.target.value)}>{currencies.map((c) => <option key={c}>{c}</option>)}</select></label></div>
      <div className="shared-summary"><article><span>Income</span><strong>{new Intl.NumberFormat("en-US", { style: "currency", currency }).format(income)}</strong></article><article><span>Expenses</span><strong>{new Intl.NumberFormat("en-US", { style: "currency", currency }).format(expense)}</strong></article><article><span>Net</span><strong>{new Intl.NumberFormat("en-US", { style: "currency", currency }).format(income - expense)}</strong></article></div>
      <section className="shared-transactions"><h4>Transactions</h4>{loading ? <p>Loading shared activity…</p> : displayed.length ? <TransactionCards transactions={displayed} onSelect={(tx) => openTransaction(tx)} subtitleFor={(tx) => `Added by ${actor(tx.user_id)}`}/> : <div className="shared-empty"><p>{transactions.length ? "No transactions for this month and currency." : "Your shared activity starts here. Add a transaction to begin."}</p></div>}</section>
    </>}
  </section>;
}
