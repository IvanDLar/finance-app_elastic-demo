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
import TransactionsInsights from './Components/TransactionsInsights';
import SharedSpaces, { NotificationBell, type SharedSpace } from './Components/SharedSpaces';
import type { SharedTransaction } from './Components/sharedApi';
import { sharedCall } from './Components/sharedApi';
import styles from './Components/BudgetDashboard/BudgetDashboard.module.css';
import formStyles from './Components/AddTransactionWidget/AddTransactionWidget.module.css';
import { apiFetch } from './telemetry';
import type { Categories } from './Types/Categories';

const cognitoEnabled = process.env.NEXT_PUBLIC_COGNITO_ENABLED === 'true';

function endCognitoSession() {
  localStorage.removeItem('coinleaf-demo-user');
  const form = document.createElement('form');
  form.method = 'post';
  form.action = '/logout';
  document.body.appendChild(form);
  form.submit();
}

type User = { id: string; display_name: string; email: string };
type Tx = { id: string; user_id: string; description: string; payee: string; amount: string; currency: string; category: string; transaction_date: string };
type Form = { title: string; payee: string; amount: string; income: boolean; category: string; date: string; currency: string };
type DashboardQuery = {
  items: Tx[];
  page: number;
  total: number;
  total_income: string;
  total_expenses: string;
  income_count?: number;
  expense_count?: number;
  period_count: number;
  currencies: string[];
  expenses_by_category: { category: string; amount: string }[];
};
const pageSizes = [5, 10, 25, 50];
const categories = ['Pets','Dinning','Groceries','Shopping','Transit','Entertainment','Bills & Fees','Gifts','Beauty','Work','Travel','Balance Correction','Income','Housing','Health'];
const today = () => new Date().toLocaleDateString('en-CA');
const empty = (): Form => ({ title:'', payee:'', amount:'', income:false, category:'Bills & Fees', date:today(), currency:'USD' });

export default function Home() {
  const [users,setUsers] = useState<User[]>([]);
  const [user,setUser] = useState('');
  const [choice,setChoice] = useState('');
  const [signedInProfile,setSignedInProfile] = useState<User | null>(null);
  const [testProfiles,setTestProfiles] = useState<User[]>([]);
  const [dashboard,setDashboard] = useState<DashboardQuery | null>(null);
  const [recentPage,setRecentPage] = useState(1);
  const [recentPageSize,setRecentPageSize] = useState(10);
  const [draftPageSize,setDraftPageSize] = useState(10);
  const [preferencesLoading,setPreferencesLoading] = useState(false);
  const [preferencesError,setPreferencesError] = useState('');
  const [preferencesSaved,setPreferencesSaved] = useState(false);
  const [detailOrigin,setDetailOrigin] = useState<'dashboard'|'transactions'>('dashboard');
  const [month,setMonth] = useState('');
  const [currency,setCurrency] = useState('USD');
  const [form,setForm] = useState<Form>(empty);
  const [editing,setEditing] = useState('');
  const [sharedSpaces,setSharedSpaces] = useState<SharedSpace[]>([]);
  const [formTargetSpaceId,setFormTargetSpaceId] = useState('personal');
  const [formReturnSpaceId,setFormReturnSpaceId] = useState<string|null>(null);
  const [sharedFocus,setSharedFocus] = useState<{spaceId:string;transactionId:string|null;nonce:number}>({spaceId:'',transactionId:null,nonce:0});
  const [view,setView] = useState<'dashboard'|'transactions'|'detail'|'form'|'profile'|'preferences'|'store'|'spaces'>('dashboard');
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
    let cancelled = false;
    setMonth(today().slice(0,7));
    if (cognitoEnabled) {
      localStorage.removeItem('coinleaf-demo-user');
      apiFetch('/me', {}, 'profile.current').then((data: { profile: User; test_profiles: User[] }) => {
        if (cancelled) return;
        if (!data?.profile?.id) throw new Error('Unable to load your profile.');
        const tests = data.test_profiles || [];
        setSignedInProfile(data.profile);
        setTestProfiles(tests);
        setUsers([data.profile, ...tests]);
        setUser(data.profile.id);
      }).catch(() => {
        if (!cancelled) setError('Unable to load your profile. Refresh the page to try again.');
      }).finally(() => { if (!cancelled) setLoading(false); });
    } else {
      const saved = localStorage.getItem('coinleaf-demo-user') || '';
      apiFetch('/users', {}, 'users.list').then((data: User[]) => {
        if (cancelled) return;
        setUsers(data || []);
        if (data?.some((u: User) => u.id === saved)) setUser(saved);
        setChoice(data?.[0]?.id || '');
      }).catch(e => { if (!cancelled) setError(e.message); })
      .finally(() => { if (!cancelled) setLoading(false); });
    }
    return () => { cancelled = true; };
  }, []);
  const load = useCallback(async () => {
    if (!user || !month) return;
    const generation = ++requestGeneration.current;
    setLoading(true);
    setError('');
    const [year, monthNumber] = month.split('-').map(Number);
    const lastDay = new Date(Date.UTC(year, monthNumber, 0)).getUTCDate();
    try {
      const data: DashboardQuery = await sharedCall(user, '/transactions/query', {
        method: 'POST',
        body: JSON.stringify({
          currency, from: month + '-01', to: month + '-' + lastDay,
          page: recentPage, page_size: recentPageSize, sort: 'date', direction: 'asc',
        }),
      }, 'transactions.recent');
      if (requestGeneration.current === generation) {
        setDashboard(data);
        setRecentPage(data.page);
      }
    } catch (error) {
      if (requestGeneration.current === generation) {
        setDashboard(null);
        setError(error instanceof Error ? error.message : 'Unable to load transactions');
      }
    } finally {
      if (requestGeneration.current === generation) setLoading(false);
    }
  }, [user, month, currency, recentPage, recentPageSize]);

  useEffect(() => {
    if (view === 'dashboard') void load();
    return () => { requestGeneration.current++; };
  }, [load,view]);

  useEffect(() => {
    if (!user) return;
    let active = true;
    setPreferencesLoading(true);
    setPreferencesError('');
    sharedCall(user, '/me/preferences', {}, 'preferences.read')
      .then(data => {
        if (!active || !pageSizes.includes(data?.recent_page_size)) return;
        setRecentPageSize(data.recent_page_size);
        setDraftPageSize(data.recent_page_size);
        setRecentPage(1);
      })
      .catch(() => {
        if (active) setPreferencesError('Unable to load preferences.');
      })
      .finally(() => { if (active) setPreferencesLoading(false); });
    return () => { active = false; };
  }, [user]);

  async function savePreferences(event: React.FormEvent) {
    event.preventDefault();
    const session = sessionGeneration.current;
    setPreferencesLoading(true);
    setPreferencesSaved(false);
    setPreferencesError('');
    try {
      const data = await sharedCall(user, '/me/preferences', {
        method: 'PATCH',
        body: JSON.stringify({ recent_page_size: draftPageSize }),
      }, 'preferences.save');
      if (session !== sessionGeneration.current) return;
      setRecentPageSize(data.recent_page_size);
      setRecentPage(1);
      setPreferencesSaved(true);
    } catch {
      if (session === sessionGeneration.current) setPreferencesError('Unable to save preferences. Try again.');
    } finally {
      if (session === sessionGeneration.current) setPreferencesLoading(false);
    }
  }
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
  const income = Number(dashboard?.total_income || 0);
  const expense = Number(dashboard?.total_expenses || 0);
  const totalPages = Math.max(1, Math.ceil((dashboard?.total || 0) / recentPageSize));
  const graphRows = (dashboard?.expenses_by_category || []).map(({ category, amount }, index) => ({
    id:index, date:month + '-01', name:category, payee:'', amount:Number(amount),
    category:category as Categories, account_id:null, is_income:false,
  }));

  function selectTransaction(transaction: Tx, origin: 'dashboard'|'transactions') {
    setSelected(transaction);
    setDetailOrigin(origin);
    setView('detail');
  }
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
      await (sharedTarget ? sharedCall(user, path, { method:editing ? 'PATCH' : 'POST', body }, editing ? 'shared-transactions.update' : 'shared-transactions.create') : sharedCall(user, path, { method:editing ? 'PATCH' : 'POST', body }, editing ? 'transactions.update' : 'transactions.create'));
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
        setView(editing ? detailOrigin : 'dashboard');
      }
    } catch(e) { if (session === sessionGeneration.current) setError(e instanceof Error ? e.message : 'Unable to save'); } finally { if (session === sessionGeneration.current) setSaving(false); }
  }
  async function remove(id: string) { const session = sessionGeneration.current; setError(''); try { await sharedCall(user, `/transactions/${encodeURIComponent(id)}`, {method:'DELETE'}, 'transactions.delete'); if (session === sessionGeneration.current) { setSelected(null); setView(detailOrigin); } } catch(e) { if (session === sessionGeneration.current) setError(e instanceof Error ? e.message : 'Unable to delete'); } }
  function logout() {
    if (cognitoEnabled) return endCognitoSession();
    sessionGeneration.current++; requestGeneration.current++; transactionAttempt.current=null; localStorage.removeItem('coinleaf-demo-user'); setUser(''); setDashboard(null); setRecentPage(1); setRecentPageSize(10); setDraftPageSize(10); setPreferencesSaved(false); setPreferencesError(''); setDetailOrigin('dashboard'); setSelected(null); setSharedSpaces([]); setSharedFocus({spaceId:'',transactionId:null,nonce:sharedFocus.nonce+1}); setForm(empty()); setFormTargetSpaceId('personal'); setFormReturnSpaceId(null); setEditing(''); setLoading(false); setSaving(false); setView('dashboard'); }
  function addTransaction() { setForm(empty()); setEditing(''); setFormTargetSpaceId('personal'); setFormReturnSpaceId(null); setView('form'); }
  function cancelTransaction() {
    if (formReturnSpaceId) {
      setSharedFocus(previous => ({ spaceId:formReturnSpaceId, transactionId:null, nonce:previous.nonce+1 }));
      setView('spaces');
    } else setView(editing ? 'detail' : 'dashboard');
    setError('');
  }
  function selectTestProfile(id: string) {
    if (!signedInProfile || (id !== signedInProfile.id && !testProfiles.some(profile => profile.id === id))) return;
    sessionGeneration.current++;
    requestGeneration.current++;
    sharedSpaceGeneration.current++;
    transactionAttempt.current = null;
    setUser(id);
    setDashboard(null);
    setRecentPage(1);
    setRecentPageSize(10);
    setDraftPageSize(10);
    setPreferencesSaved(false);
    setPreferencesError('');
    setPreferencesLoading(false);
    setDetailOrigin('dashboard');
    setSelected(null);
    setSharedSpaces([]);
    setSharedFocus(previous => ({ spaceId:'', transactionId:null, nonce:previous.nonce + 1 }));
    setForm(empty());
    setFormTargetSpaceId('personal');
    setFormReturnSpaceId(null);
    setEditing('');
    setSaving(false);
    setError('');
    setView('dashboard');
  }
  const testingProfile = !!signedInProfile && user !== signedInProfile.id;
  const active = users.find(u=>u.id===user);
  return <>
    <nav className="nav" aria-label="Main navigation"><button type="button" className="nav-greeting" onClick={()=>setView('dashboard')}>{active ? `Hi, ${active.display_name.split(/[@\s]/)[0]}` : 'Coinleaf'}</button>{user && <><div className="nav-links"><button type="button" onClick={()=>setView('dashboard')}>Home</button><button type="button" onClick={()=>setView('transactions')}>Transactions</button><button type="button" onClick={()=>setView('store')}>Store</button><button type="button" onClick={()=>setView('spaces')}>Shared Spending</button></div><button type="button" className="nav-shared-mobile" onClick={()=>setView('spaces')}>Shared Spending</button><NotificationBell key={user} userId={user} users={users} onOpenComment={(spaceId,transactionId)=>{setSharedFocus(previous=>({spaceId,transactionId,nonce:previous.nonce+1}));setView('spaces');}}/><button type="button" className="nav-profile" aria-label="Profile" onClick={()=>setView('profile')}><PersonOutlineIcon /></button></>}</nav>
    {testingProfile && <aside className="test-profile-banner" role="status">
      <span>Testing as {active?.display_name}</span>
      <button type="button" className="button secondary" onClick={()=>selectTestProfile(signedInProfile!.id)}>Return to my profile</button>
    </aside>}
    {error && view !== 'spaces' && <p role="alert" className="notice error">{error}</p>}
    {!user ? <section className="panel"><h1>Welcome to Coinleaf</h1><p>{cognitoEnabled ? 'Your signed-in profile will open automatically.' : 'Mock login for local development. No password or security is provided.'}</p>{loading ? <p>Loading profile…</p> : cognitoEnabled ? <button className="button" onClick={()=>window.location.reload()}>Retry</button> : users.length === 0 ? <p>No users available. Check that the API is running and a user is seeded.</p> : <form onSubmit={e=>{e.preventDefault();localStorage.setItem('coinleaf-demo-user',choice);setUser(choice);}}><label>Choose a local user<select value={choice} onChange={e=>setChoice(e.target.value)}>{users.map(u=><option value={u.id} key={u.id}>{u.display_name} ({u.email})</option>)}</select></label><button className="button">Continue</button></form>}{cognitoEnabled && <button className="button secondary" onClick={logout}>Log out</button>}</section>
    : view === 'profile' ? <section className="panel profile-panel">
      <h1>Profile</h1>
      {(!signedInProfile || signedInProfile.display_name !== signedInProfile.email) && <p>{signedInProfile?.display_name || active?.display_name}</p>}
      <p>{signedInProfile?.email || active?.email}</p>
      {!cognitoEnabled && <p>Mock local session</p>}
      {cognitoEnabled && testProfiles.length > 0 && <section className="test-profile-list" aria-label="Test profiles">
        <h2>Test profiles</h2>
        {testProfiles.map(profile => <button type="button" className="button secondary" key={profile.id}
          disabled={user === profile.id} onClick={()=>selectTestProfile(profile.id)}>Open {profile.display_name}</button>)}
        {testingProfile && <button type="button" className="button" onClick={()=>selectTestProfile(signedInProfile!.id)}>Return to my profile</button>}
      </section>}
      <div className="actions">
        <button className="button" onClick={()=>setView('dashboard')}>Back</button>
        <button className="button secondary" onClick={()=>{setDraftPageSize(recentPageSize);setPreferencesSaved(false);setView('preferences');}}>Preferences</button>
        <button className="button secondary" onClick={logout}>Log out</button>
      </div>
      <ApiExplorer key={user} userId={user}/>
    </section>
    : view === 'preferences' ? <section className="panel">
      <h1>Preferences</h1>
      <form onSubmit={savePreferences}>
        <label>Recent transactions per page
          <select value={draftPageSize} disabled={preferencesLoading} onChange={event=>{setDraftPageSize(Number(event.target.value));setPreferencesSaved(false);}}>
            {pageSizes.map(size=><option key={size} value={size}>{size}</option>)}
          </select>
        </label>
        {preferencesError && <p role="alert">{preferencesError}</p>}
        {preferencesSaved && <p role="status">Preferences saved.</p>}
        <div className="actions">
          <button className="button" disabled={preferencesLoading}>Save preferences</button>
          <button type="button" className="button secondary" onClick={()=>setView('profile')}>Back to profile</button>
        </div>
      </form>
    </section>
    : view === 'transactions' ? null
    : view === 'spaces' ? <SharedSpaces key={`${user}:${sharedFocus.nonce}`} userId={user} users={users} initialSpaceId={sharedFocus.spaceId} initialTransactionId={sharedFocus.transactionId} onExit={()=>setView('dashboard')} onAdd={addForSpace} onEdit={editShared} onSpacesChange={setSharedSpaces}/>
    : view === 'store' ? <Store key={user} userId={user}/>
    : view === 'detail' && selected ? <section className="panel transaction-detail"><button type="button" className="detail-back" onClick={()=>setView(detailOrigin)}>← Back to transactions</button><div className="detail-heading"><TransactionIcon category={selected.category}/><div><h1>{selected.description}</h1><p>{selected.category}</p></div><TransactionAmount transaction={selected}/></div><dl><div><dt>Payee</dt><dd>{selected.payee || '—'}</dd></div><div><dt>Date</dt><dd>{selected.transaction_date.slice(0,10)}</dd></div><div><dt>Currency</dt><dd>{selected.currency}</dd></div><div><dt>Transaction ID</dt><dd>{selected.id}</dd></div></dl><div className="actions"><button type="button" className="button" onClick={()=>edit(selected)}>Edit transaction</button><button type="button" className="button danger" onClick={()=>{if (window.confirm('Delete this transaction?')) void remove(selected.id);}}>Delete transaction</button></div></section>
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
    : <main className={styles.page}>
      <div className="month">
        <MonthPicker value={month} onChange={value=>{setMonth(value);setRecentPage(1);}}/>
        <label className="currency-filter">Currency
          <select value={currency} onChange={event=>{setCurrency(event.target.value);setRecentPage(1);}}>
            {Array.from(new Set(['USD',currency,...(dashboard?.currencies || [])])).sort().map(code=><option key={code}>{code}</option>)}
          </select>
        </label>
      </div>
      <div className={styles['mobile-total']}><TotalSpentWidget total={income-expense} transactionCount={dashboard?.period_count || 0} type="Total" currency={currency}/></div>
      <div className={styles['total-spent__section']}>
        <TotalSpentWidget total={income} transactionCount={dashboard?.income_count || 0} type="Income" currency={currency}/>
        <TotalSpentWidget total={expense} transactionCount={dashboard?.expense_count || 0} type="Expense" currency={currency}/>
      </div>
      <div className={styles['information__section']}>
        <div className={styles['information__graph']}><h2>Expenses by Category</h2>{loading ? <p>Loading expenses…</p> : <SpendingGraph transactions={graphRows} currency={currency}/>}</div>
        <section id="transactions" className={styles['transactions__section']}>
          <h2>Recent Transactions</h2>
          {loading ? <p>Loading transactions…</p> : !dashboard?.items?.length ? <p>No transactions this month.</p> :
            <TransactionCards transactions={dashboard.items} preserveOrder onSelect={transaction=>selectTransaction(transaction,'dashboard')}/>}
          {dashboard && dashboard.total > 0 && <nav aria-label="Recent transaction pages" className="actions">
            <button type="button" className="button secondary" disabled={loading || recentPage <= 1} onClick={()=>setRecentPage(page=>page-1)}>Previous</button>
            <span aria-live="polite">Page {recentPage} of {totalPages} · {dashboard.total} transactions</span>
            <button type="button" className="button secondary" disabled={loading || recentPage >= totalPages} onClick={()=>setRecentPage(page=>page+1)}>Next</button>
          </nav>}
        </section>
      </div>
      <div className={styles['add-transaction__section']}><button className="button" onClick={addTransaction}>Add Transaction</button></div>
    </main>}
    {user && <TransactionsInsights key={user} userId={user} active={view==='transactions'} onSelect={transaction=>selectTransaction(transaction,'transactions')}/>}
    {user && view !== 'spaces' && <MobileNav view={view} onHome={()=>{setView('dashboard');window.scrollTo({top:0,behavior:'smooth'});}} onTransactions={()=>setView('transactions')} onAdd={addTransaction} onProfile={()=>setView('profile')} onLogout={logout} onStore={()=>setView('store')}/>}
  </>;
}
