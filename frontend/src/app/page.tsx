export default function Home() {
  return (
    <main className="shell">
      <aside className="sidebar">
        <div className="brand"><span className="brand-mark">L</span> ledgerly</div>
        <p className="nav-label">WORKSPACE</p>
        <a className="nav-item active" href="/">Overview</a>
        <a className="nav-item" href="#">Transactions</a>
        <a className="nav-item" href="#">Cards</a>
        <a className="nav-item" href="#">Payments</a>
        <div className="sidebar-bottom">
          <p className="nav-label">DEMO ENVIRONMENT</p>
          <span className="environment"><i /> Sandbox mode</span>
        </div>
      </aside>
      <section className="content">
        <header className="topbar">
          <div><p className="eyebrow">BUSINESS ACCOUNT</p><h1>Overview</h1></div>
          <span className="avatar">GK</span>
        </header>
        <div className="welcome">
          <div><p className="eyebrow light">YOUR BUSINESS ACCOUNT</p><h2>Good morning</h2><p>Your business finances, all in one place.</p></div>
          <span className="account-tag">USD · Business checking</span>
        </div>
        <div className="metrics">
          <article className="metric primary"><p>Available balance</p><strong>$500.00</strong><span>Demo balance · not connected to a bank</span></article>
          <article className="metric"><p>Ledger balance</p><strong>$500.00</strong><span>Posted funds</span></article>
          <article className="metric"><p>Pending holds</p><strong>$0.00</strong><span>Reserved for card purchases</span></article>
        </div>
        <section className="panel">
          <div className="panel-heading"><div><h3>Recent activity</h3><p>Your latest account activity will appear here.</p></div><span className="status">Phase 1 foundation</span></div>
          <div className="empty"><div className="empty-icon">↗</div><strong>No transactions yet</strong><p>Ledger entries and payment activity will show here as we build the workflow.</p></div>
        </section>
        <footer>Ledgerly · Demo environment · All customer data is fictional</footer>
      </section>
    </main>
  );
}
