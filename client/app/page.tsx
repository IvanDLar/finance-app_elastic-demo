'use client';

import { useCallback, useEffect, useRef, useState } from 'react';
import PersonOutlineIcon from '@mui/icons-material/PersonOutline';
import TotalSpentWidget from './Components/TotalSpentWidget/TotalSpentWidget';
import SpendingGraph from './Components/SpendingGraph/SpendingGraph';
import CategoryIcon from './Components/CategoryIcon/CategoryIcon';
import { MonthPicker, TransactionDatePicker } from './Components/DateControls';
import { TransactionAmount, TransactionCards, TransactionIcon } from './Components/TransactionCards';
import MobileNav from './Components/MobileNav';
import ApiExplorer from './Components/ApiExplorer';
import Store from './Components/Store';
import SharedSpaces, { NotificationBell, type SharedSpace } from './Components/SharedSpaces';
import type { SharedTransaction } from './Components/sharedApi';
import { sharedCall } from './Components/sharedApi';
import styles from './Components/BudgetDashboard/BudgetDashboard.module.css';
import formStyles from './Components/AddTransactionWidget/AddTransactionWidget.module.css';
import { apiFetch } from './telemetry';
import type { Categories } from './Types/Categories';

type User = { id: string; display_name: string; email: string };
type Tx = { id: string; user_id: string; description: string; payee: string; amount: string; currency: string; category: string; transaction_date: string };
type Form = { title: string; payee: string; amount: string; income: boolean; category: string; date: string; currency: string };
const categories = ['Pets','Dinning','Groceries','Shopping','Transit','Entertainment','Bills & Fees','Gifts','Beauty','Work','Travel','Balance Correction','Income','Housing','Health'];
const today = () => new Date().toLocaleDateString('en-CA');
const empty = (): Form => ({ title:'', payee:'', amount:'', income:false, category:'Bills & Fees', date:today(), currency:'USD' });

export default function Home() {
  const [users,setUsers] = useState<User[]>([]);
  const [user,setUser] = useState('');
  const [choice,setChoice] = useState('');
  const [rows,setRows] = useState<Tx[]>([]);
  const [month,setMonth] = useState('');
  const [currency,setCurrency] = useState('USD');
  const [form,setForm] = useState<Form>(empty);
  const [editing,setEditing] = useState('');
  const [sharedSpaces,setSharedSpaces] = useState<SharedSpace[]>([]);
  const [formTargetSpaceId,setFormTargetSpaceId] = useState('personal');
  const [formReturnSpaceId,setFormReturnSpaceId] = useState<string|null>(null);
  const [sharedFocus,setSharedFocus] = useState<{spaceId:string;transactionId:string|null;nonce:number}>({spaceId:'',transactionId:null,nonce:0});
  const [view,setView] = useState<'dashboard'|'transactions'|'history'|'detail'|'form'|'profile'|'store'|'spaces'>('dashboard');
  const [selected,setSelected] = useState<Tx | null>(null);
  const [error,setError] = useState('');
  const [loading,setLoading] = useState(true);
  const [saving,setSaving] = useState(false);
  const [categoryOpen,setCategoryOpen] = useState(false);
  const requestGeneration = useRef(0);
  const sessionGeneration = useRef(0);
  const sharedSpaceGeneration = useRef(0);
  const transactionAttempt = useRef<{ fingerprint:string; id:string } | null>(null);

  useEffect(() => {
    setMonth(today().slice(0,7));
    const saved = localStorage.getItem('coinleaf-demo-user') || '';
    apiFetch('/users', {}, 'users.list').then((data: User[]) => {
      setUsers(data || []);
      if (data?.some((u: User) => u.id === saved)) setUser(saved);
      setChoice(data?.[0]?.id || '');
    }).catch(e => setError(e.message)).finally(() => setLoading(false));
  }, []);
  const load = useCallback(async () => {
    if (!user) return;
    const generation = ++requestGeneration.current;
    setLoading(true); setError('');
    try { const data = await apiFetch(`/transactions?user_id=${encodeURIComponent(user)}`, {}, 'transactions.list'); if (requestGeneration.current === generation) setRows(data || []); }
    catch(e) { if (requestGeneration.current === generation) { setRows([]); setError(e instanceof Error ? e.message : 'Unable to load transactions'); } }
    finally { if (requestGeneration.current === generation) setLoading(false); }
  }, [user]);
  useEffect(() => { setRows([]); if (user) void load(); }, [user,load]);
  useEffect(() => {
    if (!user) { setSharedSpaces([]); return; }
    let cancelled = false;
    const refreshSpaces = async () => {
      const generation = ++sharedSpaceGeneration.current;
      try { const data = await sharedCall(user, '/shared-spaces', {}, 'shared-spaces.list'); if (!cancelled && generation === sharedSpaceGeneration.current) setSharedSpaces(data || []); }
      catch { /* Keep the last known destinations during transient failures. */ }
    };
    void refreshSpaces();
    window.addEventListener('focus', refreshSpaces);
    window.addEventListener('sharedspaces:refresh', refreshSpaces);
    return () => { cancelled = true; sharedSpaceGeneration.current++; window.removeEventListener('focus', refreshSpaces); window.removeEventListener('sharedspaces:refresh', refreshSpaces); };
  }, [user]);
  const displayed = rows.filter(t => t.transaction_date.slice(0,7) === month && t.currency === currency);
  const incomes = displayed.filter(t => Number(t.amount)>0);
  const expenses = displayed.filter(t => Number(t.amount)<0);
  const income = incomes.reduce((s,t)=>s+Number(t.amount),0);
  const expense = expenses.reduce((s,t)=>s-Number(t.amount),0);
  const graphRows = expenses.map((t,i)=>({ id:i, date:t.transaction_date, name:t.description, payee:t.payee, amount:Math.abs(Number(t.amount)), category:t.category as Categories, account_id:null, is_income:false }));
  function edit(t: Tx) { setEditing(t.id); setFormTargetSpaceId('personal'); setFormReturnSpaceId(null); setForm({ title:t.description, payee:t.payee || '', amount:String(Math.abs(Number(t.amount))), income:Number(t.amount)>0, category:t.category, date:t.transaction_date.slice(0,10), currency:t.currency }); setView('form'); }
  function addForSpace(spaceId: string) {
    setEditing('');
    setFormTargetSpaceId(spaceId);
    setFormReturnSpaceId(spaceId);
    setForm(empty());
    setView('form');
  }
  function editShared(t: SharedTransaction, spaceId: string) {
    setEditing(t.id);
    setFormTargetSpaceId(spaceId);
    setFormReturnSpaceId(spaceId);
    setForm({
      title: t.description,
      payee: t.payee || '',
      amount: String(Math.abs(Number(t.amount))),
      income: Number(t.amount) > 0,
      category: t.category,
      date: t.transaction_date.slice(0, 10),
      currency: t.currency,
    });
    setView('form');
  }
  async function submit(e: React.FormEvent) {
    e.preventDefault(); setSaving(true); setError('');
    const session = sessionGeneration.current;
    const n = Number(form.amount);
    if (!Number.isFinite(n) || n <= 0) {
      setError('Enter an amount greater than zero.');
      setSaving(false);
      return;
    }
    if (formTargetSpaceId !== 'personal' && !sharedSpaces.some(space => space.id === formTargetSpaceId)) {
      setError('That shared destination is unavailable. Choose another destination or refresh shared spaces.');
      setSaving(false);
      return;
    }
    const sharedTarget = formTargetSpaceId !== 'personal';
    const transactionPayload = {
      description: form.title,
      payee: form.payee,
      amount: (form.income ? n : -n).toFixed(2),
      currency: form.currency,
      category: form.category,
      transaction_date: form.date,
    };
    const fingerprint = JSON.stringify({ user, space: formTargetSpaceId, payload: transactionPayload });
    if (!editing && sharedTarget && transactionAttempt.current?.fingerprint !== fingerprint) {
      transactionAttempt.current = { fingerprint, id: crypto.randomUUID() };
    }
    try {
      const targetPath = sharedTarget ? `/shared-spaces/${encodeURIComponent(formTargetSpaceId)}/transactions` : '/transactions';
      const path = editing ? `${targetPath}/${encodeURIComponent(editing)}` : targetPath;
      const body = sharedTarget
        ? JSON.stringify(editing ? transactionPayload : { ...transactionPayload, request_id:transactionAttempt.current?.id || crypto.randomUUID() })
        : JSON.stringify({ user_id:user, ...transactionPayload });
      await (sharedTarget ? sharedCall(user, path, { method:editing ? 'PATCH' : 'POST', body }, editing ? 'shared-transactions.update' : 'shared-transactions.create') : apiFetch(path, { method:editing ? 'PATCH' : 'POST', body }, editing ? 'transactions.update' : 'transactions.create'));
      if (session !== sessionGeneration.current) return;
      transactionAttempt.current = null;
      setEditing(''); setForm(empty());
      if (sharedTarget) {
        setSharedFocus(previous => ({ spaceId: formTargetSpaceId, transactionId: null, nonce: previous.nonce + 1 }));
        setView('spaces');
        window.dispatchEvent(new Event('sharedspaces:refresh'));
      } else {
        setFormTargetSpaceId('personal');
        setFormReturnSpaceId(null);
        setView('dashboard');
        await load();
      }
    } catch(e) { if (session === sessionGeneration.current) setError(e instanceof Error ? e.message : 'Unable to save'); } finally { if (session === sessionGeneration.current) setSaving(false); }
  }
  async function remove(id: string) { const session = sessionGeneration.current; setError(''); try { await apiFetch(`/transactions/${encodeURIComponent(id)}`, {method:'DELETE'}, 'transactions.delete'); if (session === sessionGeneration.current) { setSelected(null); setView('dashboard'); await load(); } } catch(e) { if (session === sessionGeneration.current) setError(e instanceof Error ? e.message : 'Unable to delete'); } }
  function logout() { sessionGeneration.current++; requestGeneration.current++; transactionAttempt.current=null; localStorage.removeItem('coinleaf-demo-user'); setUser(''); setRows([]); setSelected(null); setSharedSpaces([]); setSharedFocus({spaceId:'',transactionId:null,nonce:sharedFocus.nonce+1}); setForm(empty()); setFormTargetSpaceId('personal'); setFormReturnSpaceId(null); setEditing(''); setLoading(false); setSaving(false); setView('dashboard'); }
  function addTransaction() { setForm(empty()); setEditing(''); setFormTargetSpaceId('personal'); setFormReturnSpaceId(null); setView('form'); }
  function cancelTransaction() {
    if (formReturnSpaceId) {
      setSharedFocus(previous => ({ spaceId:formReturnSpaceId, transactionId:null, nonce:previous.nonce+1 }));
      setView('spaces');
    } else setView('dashboard');
    setError('');
  }
  const active = users.find(u=>u.id===user);
  return <>
    <nav className="nav" aria-label="Main navigation"><button type="button" className="nav-greeting" onClick={()=>setView('dashboard')}>{active ? `Hi, ${active.display_name.split(' ')[0]}` : 'Coinleaf'}</button>{user && <><div className="nav-links"><button type="button" onClick={()=>setView('dashboard')}>Home</button><button type="button" onClick={()=>{setView('transactions');setTimeout(()=>document.getElementById('transactions')?.scrollIntoView({behavior:'smooth'}),0);}}>Transactions</button><button type="button" onClick={()=>setView('history')}>History</button><button type="button" onClick={()=>setView('store')}>Store</button><button type="button" onClick={()=>setView('spaces')}>Shared Spending</button></div><button type="button" className="nav-shared-mobile" onClick={()=>setView('spaces')}>Shared Spending</button><NotificationBell userId={user} users={users} onOpenComment={(spaceId,transactionId)=>{setSharedFocus(previous=>({spaceId,transactionId,nonce:previous.nonce+1}));setView('spaces');}}/><button type="button" className="nav-profile" aria-label="Profile" onClick={()=>setView('profile')}><PersonOutlineIcon /></button></>}</nav>
    {error && view !== 'spaces' && <p role="alert" className="notice error">{error}</p>}
    {!user ? <section className="panel"><h1>Welcome to Coinleaf</h1><p>Mock login for local development. No password or security is provided.</p>{loading ? <p>Loading users…</p> : users.length === 0 ? <p>No users available. Check that the API is running and a user is seeded.</p> : <form onSubmit={e=>{e.preventDefault();localStorage.setItem('coinleaf-demo-user',choice);setUser(choice);}}><label>Choose a local user<select value={choice} onChange={e=>setChoice(e.target.value)}>{users.map(u=><option value={u.id} key={u.id}>{u.display_name} ({u.email})</option>)}</select></label><button className="button">Continue</button></form>}</section>
    : view === 'profile' ? <section className="panel profile-panel"><h1>Profile</h1><p>{active?.display_name}</p><p>{active?.email}</p><p>Mock local session</p><div className="actions"><button className="button" onClick={()=>setView('dashboard')}>Back</button><button className="button secondary" onClick={logout}>Log out</button></div><ApiExplorer userId={user}/></section>
    : view === 'spaces' ? <SharedSpaces key={`${user}:${sharedFocus.nonce}`} userId={user} users={users} initialSpaceId={sharedFocus.spaceId} initialTransactionId={sharedFocus.transactionId} onExit={()=>setView('dashboard')} onAdd={addForSpace} onEdit={editShared} onSpacesChange={setSharedSpaces}/>
    : view === 'store' ? <Store userId={user}/>
    : view === 'detail' && selected ? <section className="panel transaction-detail"><button type="button" className="detail-back" onClick={()=>setView('dashboard')}>← Back to transactions</button><div className="detail-heading"><TransactionIcon category={selected.category}/><div><h1>{selected.description}</h1><p>{selected.category}</p></div><TransactionAmount transaction={selected}/></div><dl><div><dt>Payee</dt><dd>{selected.payee || '—'}</dd></div><div><dt>Date</dt><dd>{selected.transaction_date.slice(0,10)}</dd></div><div><dt>Currency</dt><dd>{selected.currency}</dd></div><div><dt>Transaction ID</dt><dd>{selected.id}</dd></div></dl><div className="actions"><button type="button" className="button" onClick={()=>edit(selected)}>Edit transaction</button><button type="button" className="button danger" onClick={()=>{if (window.confirm('Delete this transaction?')) void remove(selected.id);}}>Delete transaction</button></div></section>
    : view === 'form' ? <section className="panel"><h1>{editing ? 'Edit Transaction' : 'Add Transaction'}</h1><form onSubmit={submit} className={formStyles['add-transaction-forms']}>
      <label>Shared destination{editing ? <input aria-label="Shared destination" value={formTargetSpaceId==='personal'?'Personal':sharedSpaces.find(space=>space.id===formTargetSpaceId)?.name || 'Shared space'} readOnly disabled/> : <select aria-label="Shared destination" value={formTargetSpaceId} onChange={e=>setFormTargetSpaceId(e.target.value)}><option value="personal">Personal</option>{sharedSpaces.map(space=><option key={space.id} value={space.id}>{space.name}</option>)}</select>}</label>
      <div className={formStyles['transaction-type__section']}><button type="button" className={`button ${form.income?'':'secondary'}`} aria-pressed={form.income} onClick={()=>setForm({...form,income:true})}>Income</button><button type="button" className={`button ${form.income?'secondary':''}`} aria-pressed={!form.income} onClick={()=>setForm({...form,income:false})}>Expense</button></div>
      <div className={formStyles['transaction-card__top']}><div className={formStyles['icon__section']}><button type="button" className="category-choice" aria-label="Choose category" onClick={()=>setCategoryOpen(true)}><CategoryIcon category={(categories.includes(form.category)?form.category:'Shopping') as Categories} type="static" /></button></div><div className={formStyles['amount-category__section']}><label>Amount<input type="number" min="0.01" step="0.01" required value={form.amount} onChange={e=>setForm({...form,amount:e.target.value})}/></label><span>{form.income?'+':'−'} {form.category}</span></div></div>
      <label>Title<input required value={form.title} onChange={e=>setForm({...form,title:e.target.value})}/></label>
      <label>Payee<input value={form.payee} onChange={e=>setForm({...form,payee:e.target.value})}/></label>
      <label>Currency<input maxLength={3} required value={form.currency} onChange={e=>setForm({...form,currency:e.target.value.toUpperCase()})}/></label>
      <div><p>Category</p><button type="button" className="button secondary" onClick={()=>setCategoryOpen(true)}>{form.category} · Choose category</button></div>
      {categoryOpen && <div className="modal-backdrop" role="presentation"><div className="category-modal" role="dialog" aria-modal="true" aria-label="Select a category"><h2>Select a Category</h2><div className="category-grid">{categories.map(c=><button type="button" key={c} aria-pressed={form.category===c} className="category-choice" onClick={()=>{setForm({...form,category:c});setCategoryOpen(false);}}><CategoryIcon category={c as Categories} type="static" />{c}</button>)}</div><button type="button" className="button secondary" onClick={()=>setCategoryOpen(false)}>Cancel</button></div></div>}
      <TransactionDatePicker value={form.date} onChange={date=>setForm({...form,date})}/>
      <div className="actions"><button className="button" disabled={saving}>{saving?'Saving…':'Save transaction'}</button><button type="button" className="button secondary" disabled={saving} onClick={cancelTransaction}>Cancel</button></div>
    </form></section>
    : <main className={styles.page}><div className="month"><MonthPicker value={month} onChange={setMonth}/><label className="currency-filter">Currency <select value={currency} onChange={e=>setCurrency(e.target.value)}>{Array.from(new Set(['USD',...rows.map(t=>t.currency)])).sort().map(c=><option key={c}>{c}</option>)}</select></label></div><div className={styles['mobile-total']}><TotalSpentWidget total={income-expense} transactionCount={displayed.length} type="Total" currency={currency}/></div><div className={styles['total-spent__section']}><TotalSpentWidget total={income} transactionCount={incomes.length} type="Income" currency={currency}/><TotalSpentWidget total={expense} transactionCount={expenses.length} type="Expense" currency={currency}/></div><div className={styles['information__section']}><div className={styles['information__graph']}><h2>Expenses by Category</h2>{loading ? <p>Loading expenses…</p> : <SpendingGraph transactions={graphRows} currency={currency}/>}</div><section id="transactions" className={styles['transactions__section']}><h2>{view === 'history' ? 'Transaction History' : 'Recent Transactions'}</h2>{loading ? <p>Loading transactions…</p> : (view === 'history' ? rows : displayed).length === 0 ? <p>No transactions {view === 'history' ? 'yet' : 'this month'}.</p> : <TransactionCards transactions={view === 'history' ? rows : displayed} onSelect={transaction=>{setSelected(transaction);setView('detail');}}/>}</section></div><div className={styles['add-transaction__section']}><button className="button" onClick={addTransaction}>Add Transaction</button></div></main>}
    {user && view !== 'spaces' && <MobileNav view={view} onHome={()=>{setView('dashboard');window.scrollTo({top:0,behavior:'smooth'});}} onTransactions={()=>{setView('transactions');setTimeout(()=>document.getElementById('transactions')?.scrollIntoView({behavior:'smooth'}),0);}} onAdd={addTransaction} onProfile={()=>setView('profile')} onLogout={logout} onStore={()=>setView('store')}/>}
  </>;
}
