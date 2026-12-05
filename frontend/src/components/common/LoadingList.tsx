export function LoadingList({ label, rows = 3 }: { label: string; rows?: number }) {
  return (
    <div className="loading-list" aria-label={label} role="status">
      {Array.from({ length: rows }, (_, index) => <span key={index} />)}
    </div>
  )
}
