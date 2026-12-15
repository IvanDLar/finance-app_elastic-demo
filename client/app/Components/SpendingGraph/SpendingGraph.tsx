'use client';
import { Doughnut } from 'react-chartjs-2';
import { Chart as ChartJS, ArcElement, Tooltip } from 'chart.js';
import styles from './SpendingGraph.module.css';
import type { Transaction } from '@/app/Types/Transactions';

ChartJS.register(ArcElement, Tooltip);
const colors = ['#7429ff', '#ee4665', '#a881f2', '#f2a13b', '#5d80da', '#33a69a', '#bc66bb', '#8da348'];

export default function SpendingGraph({ transactions, currency = 'USD' }: { transactions: Transaction[]; currency?: string }) {
  const totals = new Map<string, number>();
  transactions.filter(t => !t.is_income && Number.isFinite(t.amount) && t.amount > 0).forEach(t => {
    const category = t.category || 'Other';
    totals.set(category, (totals.get(category) || 0) + t.amount);
  });
  const entries = [...totals.entries()].sort((a, b) => b[1] - a[1]);
  const total = entries.reduce((sum, [, amount]) => sum + amount, 0);
  const format = (amount: number) => new Intl.NumberFormat('en-US', { style:'currency', currency }).format(amount);
  return <div className={styles.chartWrapper}>
    {entries.length ? <>
      <div className={styles.chartContainer}>
        <Doughnut aria-label="Expense breakdown by category" role="img" data={{ labels: entries.map(([name]) => name), datasets: [{ data: entries.map(([, amount]) => amount), backgroundColor: entries.map((_, i) => colors[i % colors.length]), borderWidth: 0, spacing: 3 }] }} options={{ cutout:'82%', plugins:{ tooltip:{ callbacks:{ label: context => `${context.label}: ${format(context.parsed)}` } } } }} />
        <div className={styles.chartCenter}><span>Total spent</span><strong>{format(total)}</strong></div>
      </div>
      <ul className={styles.legend} aria-label="Expenses by category">{entries.map(([name, amount], i) => <li key={name}><span className={styles.legendName}><span className={styles.dot} style={{backgroundColor:colors[i % colors.length]}} />{name}</span><strong>{format(amount)}</strong></li>)}</ul>
    </> : <p className={styles.empty}>No expenses for this month and currency yet.</p>}
  </div>;
}
