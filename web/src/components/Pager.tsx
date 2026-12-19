export default function Pager(props: {
  offset: number
  pageSize: number
  total: number
  onChange: (offset: number) => void
}) {
  const { offset, pageSize, total, onChange } = props
  if (total <= pageSize) return null
  const lastShown = Math.min(offset + pageSize, total)
  return (
    <div className="pager">
      <button disabled={offset === 0} onClick={() => onChange(Math.max(0, offset - pageSize))}>
        Anterior
      </button>
      <span>
        {offset + 1}–{lastShown} de {total}
      </span>
      <button disabled={lastShown >= total} onClick={() => onChange(offset + pageSize)}>
        Próxima
      </button>
    </div>
  )
}
