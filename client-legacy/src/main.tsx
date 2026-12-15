import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { createRoot } from 'react-dom/client'
import { tracedFetch } from './telemetry'
import './styles.css'

type User = {
  id: string
  email: string
  display_name: string
  tier: string
}

type Transaction = {
  id: string
  user_id: string
  description: string
  amount: string
  currency: string
  category: string
  transaction_date: string
  created_at: string
}

type FormValues = {
  description: string
  amount: string
  currency: string
  category: string
  transaction_date: string
}

type ExplorerRequest = {
  label: string
  method: 'GET' | 'POST' | 'PATCH' | 'DELETE'
  path: string
  requiresUser?: boolean
  body?: string
}

const apiBase = import.meta.env.VITE_API_BASE_URL ?? 'http://localhost:8080/api'
const blankForm = (): FormValues => ({
  description: '', amount: '', currency: 'USD', category: 'general', transaction_date: new Date().toISOString().slice(0, 10),
})
const explorerRequests: ExplorerRequest[] = [
  { label: 'Gateway health', method: 'GET', path: '../healthz' },
  { label: 'List users', method: 'GET', path: '/users' },
  { label: 'List transactions', method: 'GET', path: '/transactions?user_id={user_id}', requiresUser: true },
  { label: 'Create transaction', method: 'POST', path: '/transactions', requiresUser: true, body: '{\n  "user_id": "{user_id}",\n  "description": "API explorer example",\n  "amount": "12.50",\n  "currency": "USD",\n  "category": "demo",\n  "transaction_date": "2026-12-04"\n}' },
]

async function request<T>(path: string, options: RequestInit, spanName: string): Promise<T> {
  const response = await tracedFetch(`${apiBase}${path}`, options, spanName)
  if (!response.ok) {
    const details = await response.json().catch(() => ({ error: response.statusText })) as { error?: string }
    throw new Error(details.error ?? `Request failed with ${response.status}`)
  }
  if (response.status === 204) return undefined as T
  return response.json() as Promise<T>
}

function ApiExplorer({ userID }: { userID: string }) {
  const [selected, setSelected] = useState(0)
  const [payload, setPayload] = useState('')
  const [result, setResult] = useState('Select an endpoint and run it to inspect its response.')
  const [running, setRunning] = useState(false)
  const active = explorerRequests[selected]
  const resolvedPath = active.path.replace('{user_id}', userID)

  useEffect(() => setPayload(active.body ?? ''), [active])

  async function run() {
    if (active.requiresUser && !userID) return
    setRunning(true)
    try {
      const isHealth = active.path.startsWith('../')
      const url = isHealth ? `${apiBase.replace(/\/api$/, '')}/${active.path.slice(3)}` : `${apiBase}${resolvedPath}`
      const response = await tracedFetch(url, {
        method: active.method,
        headers: payload ? { 'Content-Type': 'application/json' } : undefined,
        body: payload || undefined,
      }, `ui.api-explorer.${active.method.toLowerCase()}`)
      const text = await response.text()
      setResult(`${response.status} ${response.statusText}\n\n${text || '(empty response)'}`)
    } catch (error) {
      setResult(`Request failed\n\n${error instanceof Error ? error.message : String(error)}`)
    } finally { setRunning(false) }
  }

  return <section className="card explorer">
    <div className="table-title"><h2>Gateway API explorer</h2><span>Calls remain trace-correlated</span></div>
    <div className="explorer-body">
      <label>Endpoint<select value={selected} onChange={event => setSelected(Number(event.target.value))}>{explorerRequests.map((entry, index) => <option key={entry.label} value={index}>{entry.method} · {entry.label}</option>)}</select></label>
      <p className="request-line"><code>{active.method}</code> {resolvedPath}</p>
      {active.body !== undefined && <label>JSON body<textarea value={payload} onChange={event => setPayload(event.target.value)} rows={8} /></label>}
      <button type="button" onClick={() => void run()} disabled={running || (active.requiresUser && !userID)}>{running ? 'Calling…' : 'Send request'}</button>
      <pre className="response" aria-live="polite"><code>{result}</code></pre>
    </div>
  </section>
}

function App() {
  const [users, setUsers] = useState<User[]>([])
  const [userID, setUserID] = useState('')
  const [transactions, setTransactions] = useState<Transaction[]>([])
  const [form, setForm] = useState<FormValues>(blankForm)
  const [editingID, setEditingID] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState('')

  const loadTransactions = useCallback(async (selectedUserID: string) => {
    if (!selectedUserID) return
    setBusy(true)
    try {
      const data = await request<Transaction[]>(`/transactions?user_id=${encodeURIComponent(selectedUserID)}`, { method: 'GET' }, 'ui.transactions.list')
      setTransactions(data)
    } catch (error) {
      setMessage(error instanceof Error ? error.message : 'Unable to load transactions')
    } finally {
      setBusy(false)
    }
  }, [])

  useEffect(() => {
    void (async () => {
      setBusy(true)
      try {
        const data = await request<User[]>('/users', { method: 'GET' }, 'ui.users.list')
        setUsers(data)
        if (data[0]) setUserID(data[0].id)
      } catch (error) {
        setMessage(error instanceof Error ? error.message : 'Unable to load users')
      } finally {
        setBusy(false)
      }
    })()
  }, [])

  useEffect(() => { void loadTransactions(userID) }, [userID, loadTransactions])

  function setField(field: keyof FormValues, value: string) {
    setForm(current => ({ ...current, [field]: value }))
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!userID) return
    setBusy(true)
    setMessage('')
    const body = { ...form, user_id: userID }
    try {
      if (editingID) {
        await request<Transaction>(`/transactions/${editingID}`, { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }, 'ui.transaction.update')
        setMessage('Transaction updated.')
      } else {
        await request<Transaction>('/transactions', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }, 'ui.transaction.create')
        setMessage('Transaction added.')
      }
      setForm(blankForm())
      setEditingID(null)
      await loadTransactions(userID)
    } catch (error) {
      setMessage(error instanceof Error ? error.message : 'Unable to save transaction')
    } finally {
      setBusy(false)
    }
  }

  function edit(transaction: Transaction) {
    setEditingID(transaction.id)
    setForm({ description: transaction.description, amount: transaction.amount, currency: transaction.currency, category: transaction.category, transaction_date: transaction.transaction_date })
    setMessage(`Editing ${transaction.id.slice(0, 8)}…`)
  }

  async function remove(transaction: Transaction) {
    if (!window.confirm(`Delete “${transaction.description}”?`)) return
    setBusy(true)
    try {
      await request<void>(`/transactions/${transaction.id}`, { method: 'DELETE' }, 'ui.transaction.delete')
      setMessage('Transaction deleted.')
      await loadTransactions(userID)
    } catch (error) {
      setMessage(error instanceof Error ? error.message : 'Unable to delete transaction')
    } finally {
      setBusy(false)
    }
  }

  return <main>
    <section className="hero">
      <p className="eyebrow">OpenTelemetry × Elastic APM</p>
      <h1>Transaction desk</h1>
      <p>Make changes below, then follow the single distributed trace from this browser through each Go service and PostgreSQL database.</p>
    </section>
    <section className="workspace">
      <div className="toolbar">
        <label>Acting as
          <select value={userID} onChange={event => setUserID(event.target.value)} disabled={busy}>
            {users.map(user => <option key={user.id} value={user.id}>{user.display_name} · {user.tier}</option>)}
          </select>
        </label>
        <span className="status" aria-live="polite">{message}</span>
      </div>
      <div className="grid">
        <form className="card form" onSubmit={submit}>
          <h2>{editingID ? 'Update transaction' : 'Add transaction'}</h2>
          <label>Description<input value={form.description} onChange={event => setField('description', event.target.value)} required placeholder="Coffee with colleagues" /></label>
          <label>Amount<input value={form.amount} onChange={event => setField('amount', event.target.value)} required inputMode="decimal" pattern="-?[0-9]+(\\.[0-9]{1,2})?" placeholder="-4.50" /></label>
          <div className="two-fields">
            <label>Currency<input value={form.currency} onChange={event => setField('currency', event.target.value.toUpperCase())} required maxLength={3} /></label>
            <label>Category<input value={form.category} onChange={event => setField('category', event.target.value)} required /></label>
          </div>
          <label>Date<input type="date" value={form.transaction_date} onChange={event => setField('transaction_date', event.target.value)} required /></label>
          <div className="actions">
            <button type="submit" disabled={busy || !userID}>{editingID ? 'Save changes' : 'Add transaction'}</button>
            {editingID && <button type="button" className="quiet" onClick={() => { setEditingID(null); setForm(blankForm()); setMessage('Edit cancelled.') }}>Cancel</button>}
          </div>
        </form>
        <section className="card transactions">
          <div className="table-title"><h2>Transactions</h2><span>{transactions.length} records</span></div>
          <div className="table-scroll"><table>
            <thead><tr><th>Description</th><th>Amount</th><th>Category</th><th>Date</th><th>ID</th><th /></tr></thead>
            <tbody>{transactions.length === 0
              ? <tr><td colSpan={6} className="empty">No transactions yet. Add one to create a trace.</td></tr>
              : transactions.map(transaction => <tr key={transaction.id}>
                <td>{transaction.description}</td><td className={Number(transaction.amount) < 0 ? 'negative' : 'positive'}>{transaction.currency} {transaction.amount}</td><td>{transaction.category}</td><td>{transaction.transaction_date}</td><td><code title={transaction.id}>{transaction.id.slice(0, 8)}</code></td>
                <td className="row-actions"><button type="button" onClick={() => edit(transaction)}>Edit</button><button type="button" className="danger" onClick={() => void remove(transaction)}>Delete</button></td>
              </tr>)}</tbody>
          </table></div>
        </section>
      </div>
      <ApiExplorer userID={userID} />
    </section>
  </main>
}

createRoot(document.getElementById('root')!).render(<App />)
