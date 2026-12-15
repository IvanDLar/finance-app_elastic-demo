'use client';

import { useState } from 'react';
import { ArrowBackIosNew, ArrowForwardIos, CalendarMonth } from '@mui/icons-material';

const monthName = (year: number, month: number) =>
  new Intl.DateTimeFormat('en', { month: 'long', year: 'numeric', timeZone: 'UTC' })
    .format(new Date(Date.UTC(year, month - 1, 1)));

function shiftMonth(value: string, offset: number) {
  const [year, month] = value.split('-').map(Number);
  const date = new Date(Date.UTC(year, month - 1 + offset, 1));
  return `${date.getUTCFullYear()}-${String(date.getUTCMonth() + 1).padStart(2, '0')}`;
}

export function MonthPicker({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  const [year, month] = value.split('-').map(Number);
  return <div className="month-picker" aria-label="Choose month">
    <button type="button" className="date-arrow" aria-label="Previous month" disabled={!value} onClick={() => onChange(shiftMonth(value, -1))}><ArrowBackIosNew fontSize="small" /></button>
    <h1 className="month-title" aria-live="polite">{value ? monthName(year, month) : 'Select a month'}</h1>
    <button type="button" className="date-arrow" aria-label="Next month" disabled={!value} onClick={() => onChange(shiftMonth(value, 1))}><ArrowForwardIos fontSize="small" /></button>
  </div>;
}

export function TransactionDatePicker({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  const [open, setOpen] = useState(false);
  const [visibleMonth, setVisibleMonth] = useState(value.slice(0, 7));
  const [year, month] = visibleMonth.split('-').map(Number);
  const firstDay = new Date(Date.UTC(year, month - 1, 1)).getUTCDay();
  const days = new Date(Date.UTC(year, month, 0)).getUTCDate();
  const label = value ? new Intl.DateTimeFormat('en', { month: 'long', day: 'numeric', year: 'numeric', timeZone: 'UTC' }).format(new Date(`${value}T00:00:00Z`)) : 'Choose a date';
  return <div className="date-field" onKeyDown={event => { if (event.key === 'Escape') setOpen(false); }}>
    <span id="transaction-date-label">Date</span>
    <button type="button" className="date-trigger" aria-labelledby="transaction-date-label transaction-date-value" aria-expanded={open} aria-controls="transaction-calendar" onClick={() => { setVisibleMonth(value.slice(0, 7)); setOpen(!open); }}>
      <span id="transaction-date-value">{label}</span><CalendarMonth fontSize="small" />
    </button>
    {open && <div className="calendar" id="transaction-calendar" role="group" aria-label="Choose transaction date">
      <div className="calendar-heading"><button type="button" className="date-arrow" aria-label="Previous month" onClick={() => setVisibleMonth(shiftMonth(visibleMonth, -1))}><ArrowBackIosNew fontSize="small" /></button><strong aria-live="polite">{monthName(year, month)}</strong><button type="button" className="date-arrow" aria-label="Next month" onClick={() => setVisibleMonth(shiftMonth(visibleMonth, 1))}><ArrowForwardIos fontSize="small" /></button></div>
      <div className="calendar-grid">{['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'].map(day => <span className="calendar-weekday" key={day}>{day}</span>)}{Array.from({length:firstDay}, (_, i) => <span key={`empty-${i}`} />)}{Array.from({length:days}, (_, i) => { const date = `${visibleMonth}-${String(i + 1).padStart(2, '0')}`; return <button type="button" key={date} className="calendar-day" aria-label={`${monthName(year, month)} ${i + 1}`} aria-pressed={date === value} onClick={() => { onChange(date); setOpen(false); }}>{i + 1}</button>; })}</div>
    </div>}
  </div>;
}
