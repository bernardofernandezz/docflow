import { useRef, useState } from 'react'
import { api } from '../api'
import { errorMessage } from '../format'

type Line = { name: string; ok: boolean; text: string }

export default function Upload({ onDone }: { onDone?: () => void }) {
  const input = useRef<HTMLInputElement>(null)
  const [over, setOver] = useState(false)
  const [busy, setBusy] = useState(false)
  const [lines, setLines] = useState<Line[]>([])

  async function send(list: FileList | null) {
    if (!list?.length) return
    setBusy(true)
    try {
      const { results } = await api.upload(Array.from(list))
      setLines(
        results.map((r) => ({
          name: r.name,
          ok: !r.error,
          text: r.error ?? (r.duplicate ? 'já recebido antes' : 'na fila de processamento'),
        })),
      )
      onDone?.()
    } catch (e) {
      setLines([{ name: 'Envio', ok: false, text: errorMessage(e) }])
    } finally {
      setBusy(false)
      if (input.current) input.current.value = ''
    }
  }

  return (
    <div>
      <label
        className={`dropzone${over ? ' over' : ''}`}
        onDragOver={(e) => {
          e.preventDefault()
          setOver(true)
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault()
          setOver(false)
          send(e.dataTransfer.files)
        }}
      >
        <input
          ref={input}
          type="file"
          multiple
          accept=".pdf,.png,.jpg,.jpeg,.tif,.tiff,application/pdf,image/*"
          onChange={(e) => send(e.target.files)}
          hidden
        />
        <strong>{busy ? 'Enviando…' : 'Arraste PDFs ou imagens aqui'}</strong>
        <span>ou clique para escolher · PDF, PNG, JPG, TIFF</span>
      </label>
      {lines.length > 0 && (
        <ul className="upload-results">
          {lines.map((l, i) => (
            <li key={i} className={l.ok ? 'ok' : 'err'}>
              <span className="truncate">{l.name}</span>
              <span>{l.text}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
