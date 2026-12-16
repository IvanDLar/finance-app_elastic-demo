import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, expect, test, vi } from 'vitest';
import TransactionsInsights from '../app/Components/TransactionsInsights';
import { apiFetch } from '../app/telemetry';

vi.mock('../app/telemetry', () => ({ apiFetch: vi.fn() }));
vi.mock('react-chartjs-2', () => ({ Line: () => <div>Daily balance chart</div> }));
const api = vi.mocked(apiFetch);
const row = { id:'1',description:'Train',amount:'-15.00',currency:'USD',payee:'Metro',category:'Transit',user_id:'a',transaction_date:'2026-01-01' };
const summary = {
  items:[row],total:12,page:1,page_size:10,subtotal:'-15',total_income:'25',total_expenses:'15',
  opening_balance:'200',points:[{date:'2026-01-01',balance:'210'}],currencies:['USD','EUR'],categories:['Transit'],
};

afterEach(()=>{cleanup();vi.resetAllMocks();});

test('loads all dates and keeps filters, sort and page after returning from detail',async()=>{
  const selected = vi.fn();
  api.mockImplementation(async (_,init) => ({...summary,page:JSON.parse(String(init?.body)).page}));
  const view = (active:boolean)=><TransactionsInsights active={active} userId="a" onSelect={selected}/>;
  const {rerender}=render(view(true));
  await screen.findByText('$210.00');
  expect(JSON.parse(String(api.mock.calls[0][1]?.body))).toMatchObject({from:'',to:''});
  fireEvent.change(screen.getByLabelText('Payee filter'),{target:{value:'Metro'}});
  await screen.findByText('Train');
  fireEvent.click(screen.getByRole('button',{name:'Amount'}));
  await screen.findByText('Train');
  fireEvent.click(screen.getByRole('button',{name:'Next'}));
  await screen.findByText('Page 2 of 2');
  fireEvent.click(screen.getByText('Train'));
  expect(selected).toHaveBeenCalledWith(row);
  rerender(view(false));
  rerender(view(true));
  await waitFor(()=>expect(api.mock.calls.length).toBeGreaterThanOrEqual(5));
  expect(JSON.parse(String(api.mock.calls.at(-1)?.[1]?.body))).toMatchObject({payee:'Metro',page:2,sort:'amount',direction:'asc'});
  fireEvent.change(screen.getByLabelText('Minimum amount'),{target:{value:'20'}});
  fireEvent.change(screen.getByLabelText('Maximum amount'),{target:{value:'10'}});
  expect(screen.getByRole('alert').textContent).toContain('minimum');
  fireEvent.click(screen.getByText('Reset filters'));
  await screen.findByText('Page 1 of 2');
  expect((screen.getByLabelText('Payee filter') as HTMLInputElement).value).toBe('');
});
