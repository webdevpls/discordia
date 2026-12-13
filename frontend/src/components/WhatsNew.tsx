import { Sparkles } from 'lucide-react'
import { useState } from 'react'
import { CHANGELOG } from '../changelog'
import { Modal } from './Modal'

const SEEN_KEY = 'discordia.changelog-seen'

/** Shows the newest changelog entry once per device after an update. */
export function WhatsNew() {
  const latest = CHANGELOG[0]
  const [open, setOpen] = useState(() => !!latest && localStorage.getItem(SEEN_KEY) !== latest.id)
  if (!open || !latest) return null
  const close = () => {
    localStorage.setItem(SEEN_KEY, latest.id)
    setOpen(false)
  }
  return (
    <Modal onClose={close}>
      <div className="whats-new">
        <span className="whats-new-badge">
          <Sparkles size={14} /> Novidades
        </span>
        <h3>{latest.title}</h3>
        <ul>
          {latest.items.map((item) => (
            <li key={item}>{item}</li>
          ))}
        </ul>
        <div className="actions">
          <button className="btn" onClick={close} autoFocus>
            Entendi
          </button>
        </div>
      </div>
    </Modal>
  )
}
