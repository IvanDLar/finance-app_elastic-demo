import type { Metadata } from 'next';
import './globals.css';
import './local.css';

export const metadata: Metadata = { title: 'Coinleaf', description: 'Local finance demo' };
export default function RootLayout({ children }: { children: React.ReactNode }) {
  return <html lang="en"><body>{children}</body></html>;
}
