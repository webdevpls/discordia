import { Check, Copy, Hash, Volume2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import type { ChannelKind, Group } from '../lib/types'
import { api } from '../lib/api'
import { createChannel, createGroup, joinGroup, useStore } from '../store'
import { Modal } from './Modal'

function useSubmit(action: () => Promise<unknown>, onDone: () => void) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await action()
      onDone()
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }
  return { busy, error, submit }
}

export function AddGroupModal({ onClose }: { onClose: () => void }) {
  const [mode, setMode] = useState<'create' | 'join'>('create')
  const [value, setValue] = useState('')
  const { busy, error, submit } = useSubmit(() => (mode === 'create' ? createGroup(value.trim()) : joinGroup(value.trim())), onClose)

  return (
    <Modal onClose={onClose}>
      <form onSubmit={submit} style={{ display: 'grid', gap: 14 }}>
        <h3>{mode === 'create' ? 'Criar grupo' : 'Entrar em um grupo'}</h3>
        <div className="seg">
          <button type="button" className={mode === 'create' ? 'sel' : ''} onClick={() => setMode('create')}>
            Criar novo
          </button>
          <button type="button" className={mode === 'join' ? 'sel' : ''} onClick={() => setMode('join')}>
            Tenho um convite
          </button>
        </div>
        <input
          className="input"
          autoFocus
          key={mode}
          placeholder={mode === 'create' ? 'Nome do grupo' : 'Link do convite'}
          value={value}
          onChange={(e) => setValue(e.target.value)}
        />
        {error && <div className="error">{error}</div>}
        <div className="actions">
          <button type="button" className="btn ghost" onClick={onClose}>
            Cancelar
          </button>
          <button className="btn" disabled={busy || !value.trim()}>
            {mode === 'create' ? 'Criar' : 'Entrar'}
          </button>
        </div>
      </form>
    </Modal>
  )
}

export function CreateChannelModal({ groupId, kind: initialKind, onClose }: { groupId: number; kind: ChannelKind; onClose: () => void }) {
  const [kind, setKind] = useState<ChannelKind>(initialKind)
  const [name, setName] = useState('')
  const { busy, error, submit } = useSubmit(() => createChannel(groupId, name.trim(), kind), onClose)

  return (
    <Modal onClose={onClose}>
      <form onSubmit={submit} style={{ display: 'grid', gap: 14 }}>
        <h3>Novo canal</h3>
        <div className="seg">
          <button type="button" className={kind === 'text' ? 'sel' : ''} onClick={() => setKind('text')}>
            <Hash size={16} /> Texto
          </button>
          <button type="button" className={kind === 'voice' ? 'sel' : ''} onClick={() => setKind('voice')}>
            <Volume2 size={16} /> Voz
          </button>
        </div>
        <input className="input" autoFocus placeholder="Nome do canal" value={name} onChange={(e) => setName(e.target.value)} />
        {error && <div className="error">{error}</div>}
        <div className="actions">
          <button type="button" className="btn ghost" onClick={onClose}>
            Cancelar
          </button>
          <button className="btn" disabled={busy || !name.trim()}>
            Criar canal
          </button>
        </div>
      </form>
    </Modal>
  )
}

export function InviteModal({ group, onClose }: { group: Group; onClose: () => void }) {
  const me = useStore((s) => s.me)
  const [link, setLink] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [copied, setCopied] = useState(false)
  const owner = me?.id === group.owner_id || !!group.admins?.includes(me?.id ?? -1)
  const generate = async () => {
    setBusy(true)
    setError('')
    try {
      const { token } = await api<{ token: string }>('POST', `/groups/${group.id}/invites`, {})
      setLink(`${location.origin}/?convite=${token}`)
    } catch (err) {
      setError((err as Error).message)
    }
    setBusy(false)
  }
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(link)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      /* clipboard blocked */
    }
  }
  return (
    <Modal onClose={onClose}>
      <h3>Convidar para {group.name}</h3>
      {!owner ? (
        <p>Só o dono ou os admins do grupo podem convidar pessoas.</p>
      ) : (
        <>
          <p>Cada link serve para uma pessoa só e vale por 7 dias. Quem abrir cria usuário e senha e já entra no grupo.</p>
          {link ? (
            <div className="code">
              <input className="input" readOnly value={link} onFocus={(e) => e.target.select()} />
              <button className="btn" onClick={copy}>
                {copied ? <Check size={16} /> : <Copy size={16} />}
                {copied ? 'Copiado' : 'Copiar'}
              </button>
            </div>
          ) : null}
          {error && <div className="error">{error}</div>}
          <div className="actions">
            <button className="btn" disabled={busy} onClick={generate}>
              {link ? 'Gerar outro link' : 'Gerar link de convite'}
            </button>
          </div>
        </>
      )}
    </Modal>
  )
}

export function PasswordModal({ onClose }: { onClose: () => void }) {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [done, setDone] = useState(false)
  const { busy, error, submit } = useSubmit(async () => {
    if (next !== again) throw new Error('As senhas novas não conferem.')
    await api('POST', '/me/password', { current, new: next })
    setDone(true)
  }, () => {})
  return (
    <Modal onClose={onClose}>
      <form onSubmit={submit} style={{ display: 'grid', gap: 14 }}>
        <h3>Trocar senha</h3>
        {done ? (
          <p>Senha trocada. Os outros aparelhos onde você estava logado foram desconectados.</p>
        ) : (
          <>
            <input className="input" type="password" autoFocus autoComplete="current-password" placeholder="Senha atual" value={current} onChange={(e) => setCurrent(e.target.value)} />
            <input className="input" type="password" autoComplete="new-password" placeholder="Senha nova (mínimo 8)" value={next} onChange={(e) => setNext(e.target.value)} />
            <input className="input" type="password" autoComplete="new-password" placeholder="Repita a senha nova" value={again} onChange={(e) => setAgain(e.target.value)} />
            {error && <div className="error">{error}</div>}
          </>
        )}
        <div className="actions">
          <button type="button" className="btn ghost" onClick={onClose}>
            {done ? 'Fechar' : 'Cancelar'}
          </button>
          {!done && (
            <button className="btn" disabled={busy || !current || next.length < 8 || !again}>
              Trocar
            </button>
          )}
        </div>
      </form>
    </Modal>
  )
}
