// The rows one answer of a list holds and a list shows at first: the page takes it from the `window` of each board.
// Until the first board arrives it is the server's default.
let rows = 10

export const shownRows = () => rows

export const setShownRows = (n?: number) => {
  if (n && n > 0) rows = n
}
