export const Skeleton = ({ failed }: { failed?: boolean }) =>
  failed ? null : (
    <div className="card flex flex-col gap-3 p-6">
      {[80, 60, 70].map(w => (
        <div key={w} className="shimmer h-4 rounded" style={{ width: w + '%' }} />
      ))}
    </div>
  )
