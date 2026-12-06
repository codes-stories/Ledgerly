import './globals.css';
import type { Metadata } from 'next';
export const metadata: Metadata = {
  title: 'Ledgerly | Business finances',
  description: 'Every dollar, accounted for.',
  icons: { icon: '/ledgerly-favicon.png' },
};
export default function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return <html lang="en"><body>{children}</body></html>;
}
