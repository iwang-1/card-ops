import { createRoot } from 'react-dom/client'
import { useCallback, useEffect, useState } from 'react'

const API = import.meta.env.VITE_API ?? 'http://localhost:8090'
type Card = { id: number; vendor: string; sku: string; name: string; condition: string; price_cents: number; status: string }
type Summary = Record<string, { count: number; value_cents: number }>
const NEXT: Record<string, { label: string; path: string } | undefined> = { RECEIVED: { label: 'Audit', path: 'audit' }, AUDITED: { label: 'Ship', path: 'ship' } }

function parseCsv(text: string) {   // sku,name,set,condition,price  (price in dollars)
  return text.trim().split('\n').filter(Boolean).map((line) => {
    const [sku, name, set, condition, price] = line.split(',').map((s) => s.trim())
    return { sku, name, set, condition, price_cents: Math.round(Number(price) * 100) }
  })
}

function App() {
  const [cards, setCards] = useState<Card[]>([]), [sum, setSum] = useState<Summary>({})
  const [vendor, setVendor] = useState('acme'), [csv, setCsv] = useState(''), [msg, setMsg] = useState(''), [ident, setIdent] = useState('')

  const refresh = useCallback(async () => {
    setCards(await (await fetch(`${API}/cards`)).json()); setSum(await (await fetch(`${API}/inventory/summary`)).json())
  }, [])
  useEffect(() => { refresh() }, [refresh])

  async function intake() {
    const r = await fetch(`${API}/vendors/${vendor}/intake`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ cards: parseCsv(csv) }) })
    const j = await r.json()
    setMsg(r.ok ? `Accepted ${j.accepted}, rejected ${j.rejected.length}${j.rejected.length ? ': ' + j.rejected.map((x: any) => `${x.sku || '(blank)'} ${x.reason}`).join('; ') : ''}` : j.error)
    if (r.ok) { setCsv(''); refresh() }
  }
  async function step(c: Card) {
    const n = NEXT[c.status]!
    const r = await fetch(`${API}/cards/${c.id}/${n.path}`, { method: 'POST', body: n.path === 'ship' ? JSON.stringify({ order_id: `ord-${c.id}` }) : undefined })
    if (!r.ok) setMsg((await r.json()).error)
    refresh()
  }
  async function identify(f: File) {
    const j = await (await fetch(`${API}/identify`, { method: 'POST', body: f })).json()
    setIdent(j.match ? `${j.match.name} (distance ${j.match.distance})` : 'No confident match')
  }

  return (
    <main style={{ fontFamily: 'system-ui', maxWidth: 820, margin: '2rem auto' }}>
      <h1>Card ops</h1>
      <p data-testid="summary">{['RECEIVED', 'AUDITED', 'SHIPPED'].map((s) => `${s}: ${sum[s]?.count ?? 0}`).join(' · ')}</p>
      <section>
        <h2>Vendor intake</h2>
        <input aria-label="vendor" value={vendor} onChange={(e) => setVendor(e.target.value)} />
        <textarea aria-label="cards csv" rows={4} cols={70} value={csv} onChange={(e) => setCsv(e.target.value)} placeholder="sku,name,set,condition,price" />
        <button onClick={intake}>Submit batch</button>
        {msg && <p role="status">{msg}</p>}
      </section>
      <section>
        <h2>Identify a card photo</h2>
        <input aria-label="card photo" type="file" accept="image/*" onChange={(e) => e.target.files?.[0] && identify(e.target.files[0])} />
        {ident && <p data-testid="identified">{ident}</p>}
      </section>
      <table><thead><tr><th>SKU</th><th>Name</th><th>Cond.</th><th>Price</th><th>Status</th><th /></tr></thead>
        <tbody>{cards.map((c) => (
          <tr key={c.id}><td>{c.sku}</td><td>{c.name}</td><td>{c.condition}</td><td>${(c.price_cents / 100).toFixed(2)}</td>
            <td data-testid={`status-${c.sku}`}>{c.status}</td>
            <td>{NEXT[c.status] && <button onClick={() => step(c)}>{NEXT[c.status]!.label} {c.sku}</button>}</td></tr>))}</tbody></table>
    </main>
  )
}
createRoot(document.getElementById('root')!).render(<App />)
