"use client";

import { useEffect, useState } from "react";
import { Line } from "react-chartjs-2";
import {
  Chart as ChartJS,
  LinearScale,
  PointElement,
  LineElement,
  Tooltip,
  Filler,
} from "chart.js";
import { apiFetch } from "../telemetry";
import { TransactionAmount, type TransactionRecord } from "./TransactionCards";
import "./insights.css";

ChartJS.register(LinearScale, PointElement, LineElement, Tooltip, Filler);

export type LedgerTransaction = TransactionRecord;
export type Summary = {
  items: TransactionRecord[];
  page: number;
  page_size: number;
  total: number;
  subtotal: string;
  total_income: string;
  total_expenses: string;
  opening_balance: string;
  points: { date: string; balance: string }[];
  currencies: string[];
  categories: string[];
  expenses_by_category: { category: string; amount: string }[];
  period_count: number;
  income_count: number;
  expense_count: number;
};

const defaults = {
  currency: "USD",
  from: "",
  to: "",
  page: 1,
  page_size: 10,
  sort: "date",
  direction: "desc",
  search: "",
  category: "",
  payee: "",
  kind: "",
  min_amount: "",
  max_amount: "",
};
const columns = [
  ["date", "Date"],
  ["description", "Description"],
  ["category", "Category"],
  ["payee", "Payee"],
  ["amount", "Amount"],
];
const labelDate = (time: number) =>
  new Intl.DateTimeFormat("en-US", {
    month: "short",
    day: "numeric",
    year: "numeric",
    timeZone: "UTC",
  }).format(time);

function BalanceChart({
  data,
  currency,
  from,
  to,
}: {
  data: Summary;
  currency: string;
  from: string;
  to: string;
}) {
  const format = new Intl.NumberFormat("en-US", {
    style: "currency",
    currency,
  });
  const points = data.points.map((p) => ({
    x: Date.parse(p.date),
    y: Number(p.balance),
  }));
  const closing = points.at(-1)?.y ?? Number(data.opening_balance);
  if (points.length && from && points[0].x > Date.parse(from)) {
    points.unshift({ x: Date.parse(from), y: Number(data.opening_balance) });
  }
  if (points.length && to && points[points.length - 1].x < Date.parse(to)) {
    points.push({ x: Date.parse(to), y: closing });
  }
  return (
    <section className="insights-hero" aria-label="Savings summary">
      <div className="insights-summary">
        <div>
          <h2>Net savings</h2>
          <strong>{format.format(closing)}</strong>
        </div>
        <div>
          Income<strong>{format.format(Number(data.total_income))}</strong>
        </div>
        <div>
          Spending<strong>{format.format(Number(data.total_expenses))}</strong>
        </div>
        <div>
          Net change
          <strong>
            {format.format(
              Number(data.total_income) - Number(data.total_expenses),
            )}
          </strong>
        </div>
      </div>
      <div className="insights-chart">
        {points.length ? (
          <Line
            role="img"
            aria-label="Running net savings by date"
            data={{
              datasets: [
                {
                  label: "Net savings",
                  data: points,
                  borderColor: "#6935db",
                  backgroundColor: "rgba(116,41,255,.09)",
                  fill: "start",
                  stepped: "before",
                  pointRadius: points.length > 45 ? 0 : 3,
                },
              ],
            }}
            options={{
              responsive: true,
              maintainAspectRatio: false,
              animation: false,
              interaction: { intersect: false, mode: "nearest", axis: "x" },
              plugins: {
                legend: { display: false },
                tooltip: {
                  callbacks: {
                    title: (items) => labelDate(Number(items[0].parsed.x)),
                    label: (item) => format.format(Number(item.parsed.y)),
                  },
                },
              },
              scales: {
                x: {
                  type: "linear",
                  min: points[0].x,
                  max:
                    points.length === 1
                      ? points[0].x + 86400000
                      : points[points.length - 1].x,
                  grid: { display: false },
                  ticks: {
                    maxTicksLimit: 6,
                    callback: (value) => labelDate(Number(value)),
                  },
                },
                y: {
                  ticks: { callback: (value) => format.format(Number(value)) },
                },
              },
            }}
          />
        ) : (
          <p>
            No activity in this period. Opening balance {format.format(closing)}
            .
          </p>
        )}
      </div>
    </section>
  );
}

type Props = {
  userId: string;
  onSelect: (tx: TransactionRecord) => void;
  active: boolean;
};
export default function TransactionsInsights({
  userId,
  onSelect,
  active,
}: Props) {
  const [filters, setFilters] = useState(defaults);
  const [response, setResponse] = useState<{
    data: Summary;
    query: typeof defaults;
  } | null>(null);
  const data = response?.data;
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState(false);
  const [retry, setRetry] = useState(0);
  const invalidDates = filters.from && filters.to && filters.from > filters.to;
  const invalidAmount =
    Number(filters.min_amount) < 0 ||
    Number(filters.max_amount) < 0 ||
    (filters.max_amount !== "" &&
      Number(filters.min_amount) > Number(filters.max_amount));
  const invalid = invalidDates || invalidAmount;
  useEffect(() => {
    if (!active || invalid) return;
    const controller = new AbortController();
    setLoading(true);
    setFailure(false);
    const timer = window.setTimeout(async () => {
      try {
        const result: Summary = await apiFetch(
          "/transactions/query",
          {
            method: "POST",
            headers: { "X-Demo-User-ID": userId },
            body: JSON.stringify(filters),
            signal: controller.signal,
          },
          "transactions.insights",
        );
        if (!controller.signal.aborted)
          setResponse({ data: result, query: filters });
      } catch {
        if (!controller.signal.aborted) setFailure(true);
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    }, 180);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [active, filters, invalid, userId, retry]);

  if (!active) return null;
  function apply(fields: Partial<typeof defaults>) {
    setFilters((old) => ({ ...old, page: 1, ...fields }));
  }
  function sortBy(key: string) {
    apply({
      sort: key,
      direction:
        filters.sort === key && filters.direction === "asc" ? "desc" : "asc",
    });
  }
  const pages = data
    ? Math.max(1, Math.ceil(data.total / filters.page_size))
    : 1;
  const money = new Intl.NumberFormat("en-US", {
    style: "currency",
    currency: filters.currency,
  });
  const currencies = [
    ...new Set(["USD", filters.currency, ...(data?.currencies ?? [])]),
  ].sort();
  const categories = [
    ...new Set([...(data?.categories ?? []), filters.category]),
  ]
    .filter(Boolean)
    .sort();
  const ready =
    data && response.query === filters && !loading && !invalid && !failure;
  return (
    <main className="insights-page">
      <header className="insights-heading">
        <h1>Transactions</h1>
        <div className="insights-controls">
          <label>
            From
            <input
              aria-label="From date"
              type="date"
              value={filters.from}
              onChange={(e) => apply({ from: e.target.value })}
            />
          </label>
          <label>
            To
            <input
              aria-label="To date"
              type="date"
              value={filters.to}
              onChange={(e) => apply({ to: e.target.value })}
            />
          </label>
          <label>
            Currency
            <select
              aria-label="Analysis currency"
              value={filters.currency}
              onChange={(e) =>
                apply({ currency: e.target.value, category: "" })
              }
            >
              {currencies.map((c) => (
                <option key={c}>{c}</option>
              ))}
            </select>
          </label>
        </div>
      </header>
      {invalidDates && (
        <p role="alert">Choose an end date on or after the start date.</p>
      )}
      {failure && !invalid && (
        <p role="alert">
          Could not load transactions.{" "}
          <button onClick={() => setRetry((v) => v + 1)}>Retry</button>
        </p>
      )}
      {data && !invalidDates && !failure && (
        <BalanceChart
          data={data}
          currency={response.query.currency}
          from={response.query.from}
          to={response.query.to}
        />
      )}
      <section className="insights-ledger" aria-label="Transaction details">
        <header className="insights-heading">
          <h2>Transaction details</h2>
          <button
            className="insights-reset"
            onClick={() => setFilters(defaults)}
          >
            Reset filters
          </button>
        </header>
        <div className="insights-filters">
          <label>
            Search
            <input
              aria-label="Search transactions"
              value={filters.search}
              onChange={(e) => apply({ search: e.target.value })}
              placeholder="Description or payee"
            />
          </label>
          <label>
            Category
            <select
              aria-label="Category filter"
              value={filters.category}
              onChange={(e) => apply({ category: e.target.value })}
            >
              <option value="">All categories</option>
              {categories.map((c) => (
                <option key={c}>{c}</option>
              ))}
            </select>
          </label>
          <label>
            Payee
            <input
              aria-label="Payee filter"
              value={filters.payee}
              onChange={(e) => apply({ payee: e.target.value })}
            />
          </label>
          <label>
            Type
            <select
              aria-label="Transaction type"
              value={filters.kind}
              onChange={(e) => apply({ kind: e.target.value })}
            >
              <option value="">All types</option>
              <option value="income">Income</option>
              <option value="expense">Expenses</option>
            </select>
          </label>
          <label>
            Min amount
            <input
              aria-label="Minimum amount"
              type="number"
              min="0"
              step="0.01"
              value={filters.min_amount}
              onChange={(e) => apply({ min_amount: e.target.value })}
            />
          </label>
          <label>
            Max amount
            <input
              aria-label="Maximum amount"
              type="number"
              min="0"
              step="0.01"
              value={filters.max_amount}
              onChange={(e) => apply({ max_amount: e.target.value })}
            />
          </label>
        </div>
        {invalidAmount && (
          <p role="alert">
            Enter nonnegative amounts with the minimum at or below the maximum.
          </p>
        )}
        {!invalid && loading && <p role="status">Loading transactions…</p>}
        {ready && (
          <>
            <p>
              {data.total} matching transactions · Subtotal{" "}
              {money.format(Number(data.subtotal))}
            </p>
            <div className="insights-table-wrap">
              <table>
                <thead>
                  <tr>
                    {columns.map(([key, label]) => (
                      <th
                        scope="col"
                        key={key}
                        aria-sort={
                          filters.sort === key
                            ? filters.direction === "asc"
                              ? "ascending"
                              : "descending"
                            : "none"
                        }
                      >
                        <button onClick={() => sortBy(key)}>
                          {label}
                          <span aria-hidden="true">
                            {filters.sort === key
                              ? filters.direction === "asc"
                                ? " ↑"
                                : " ↓"
                              : ""}
                          </span>
                        </button>
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {data.items.map((tx) => (
                    <tr key={tx.id}>
                      <td>{tx.transaction_date.slice(0, 10)}</td>
                      <td>
                        <button
                          className="insights-row-link"
                          onClick={() => onSelect(tx)}
                        >
                          {tx.description}
                        </button>
                      </td>
                      <td>{tx.category}</td>
                      <td>{tx.payee || "—"}</td>
                      <td>
                        <TransactionAmount transaction={tx} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {data.total === 0 && <p>No transactions match these filters.</p>}
            <div className="insights-pagination">
              <label>
                Rows per page
                <select
                  aria-label="Transactions rows per page"
                  value={filters.page_size}
                  onChange={(e) => apply({ page_size: Number(e.target.value) })}
                >
                  {[5, 10, 25, 50].map((n) => (
                    <option key={n}>{n}</option>
                  ))}
                </select>
              </label>
              <span>
                Page {data.page} of {pages}
              </span>
              <button
                disabled={data.page <= 1}
                onClick={() => apply({ page: data.page - 1 })}
              >
                Previous
              </button>
              <button
                disabled={data.page >= pages}
                onClick={() => apply({ page: data.page + 1 })}
              >
                Next
              </button>
            </div>
          </>
        )}
      </section>
    </main>
  );
}
