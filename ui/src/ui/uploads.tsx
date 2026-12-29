import { FileText, X } from 'lucide-react'

// The files a form will send: an image as its thumbnail, a document as its name; each with a remove button.
export function UploadThumbs({
  files,
  thumbs,
  onRemove,
}: {
  files: File[]
  thumbs: string[]
  onRemove: (f: File) => void
}) {
  if (!files.length) return null
  return (
    <div data-form-row className="flex flex-wrap items-center gap-2">
      {files.map((f, k) => (
        <div key={f.name + k} className="relative">
          {thumbs[k] ? (
            <img src={thumbs[k]} alt="" className="h-16 w-16 rounded-md border border-line object-cover" />
          ) : (
            <span className="inline-flex h-7 max-w-[16rem] items-center gap-1.5 rounded-lg border border-line bg-panel px-2.5 pr-6 text-12">
              <FileText className="size-3.5 flex-none text-mute" />
              <span className="min-w-0 truncate">{f.name}</span>
            </span>
          )}
          <button
            type="button"
            aria-label={'Remove ' + f.name}
            data-form-press="remove"
            onClick={() => onRemove(f)}
            className="absolute -top-1.5 -right-1.5 grid size-4 cursor-pointer place-items-center rounded-full border border-line bg-panel text-mute outline-none hover:text-fg focus-visible:ring-2 focus-visible:ring-accent"
          >
            <X className="size-3" />
          </button>
        </div>
      ))}
    </div>
  )
}
