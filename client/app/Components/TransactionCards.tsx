'use client';

import CategoryIcon from './CategoryIcon/CategoryIcon';
import type { Categories } from '../Types/Categories';

export type TransactionRecord = { id: string; user_id: string; description: string; payee: string; amount: string; currency: string; category: string; transaction_date: string };

const icons: Record<string, Categories> = {
  pets:'Pets', dinning:'Dinning', dining:'Dinning', food:'Dinning', groceries:'Groceries', shopping:'Shopping', transit:'Transit', transport:'Transit', entertainment:'Entertainment', 'bills & fees':'Bills & Fees', utilities:'Bills & Fees', gifts:'Gifts', beauty:'Beauty', work:'Work', travel:'Travel', 'balance correction':'Balance Correction', income:'Income', housing:'Housing', health:'Health',
};

export function TransactionIcon({ category }: { category: string }) {
  return <span className="transaction-icon" aria-hidden="true"><CategoryIcon category={icons[category.toLowerCase()] || 'Shopping'} type="static" /></span>;
}

export function TransactionAmount({ transaction }: { transaction: TransactionRecord }) {
  const amount = Number(transaction.amount);
  const formatted = new Intl.NumberFormat('en-US', { style:'currency', currency:transaction.currency, currencyDisplay:'symbol' }).format(Math.abs(amount));
  return <span className={`transaction-amount ${amount < 0 ? 'expense' : 'income'}`}>{amount < 0 ? '−' : '+'}{formatted}</span>;
}

export function TransactionCards({ transactions, onSelect, subtitleFor, preserveOrder = false }: { transactions: TransactionRecord[]; onSelect: (transaction: TransactionRecord) => void; subtitleFor?: (transaction: TransactionRecord) => string; preserveOrder?: boolean }) {
  const groups = new Map<string, TransactionRecord[]>();
  const ordered = preserveOrder ? transactions : [...transactions].sort((a, b) => b.transaction_date.localeCompare(a.transaction_date));
  ordered.forEach(transaction => {
    const date = transaction.transaction_date.slice(0, 10);
    groups.set(date, [...(groups.get(date) || []), transaction]);
  });
  return <div className="transaction-groups">{Array.from(groups, ([date, items]) => <section key={date} className="transaction-group">
    <h3 className="transaction-date">{new Intl.DateTimeFormat('en-US', { weekday:'long', month:'short', day:'numeric', timeZone:'UTC' }).format(new Date(`${date}T00:00:00Z`))}</h3>
    {items.map(transaction => <button type="button" className="transaction-card" key={transaction.id} onClick={() => onSelect(transaction)} aria-label={`View transaction ${transaction.description}`}>
      <TransactionIcon category={transaction.category} /><span className="transaction-card-title">{transaction.description}{subtitleFor && <small className="transaction-card-subtitle">{subtitleFor(transaction)}</small>}</span><TransactionAmount transaction={transaction} />
    </button>)}
  </section>)}</div>;
}
