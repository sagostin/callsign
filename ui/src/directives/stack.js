// v-stack on a plain <table>: on a phone each row becomes a card (the styles are
// under `table.stack` in styles/components.css). A cell there shows its
// column's heading, which is copied onto it here.
function label(table) {
  table.classList.add('stack')
  const heads = [...(table.tHead?.rows[0]?.cells || [])].map((th) => th.textContent.trim())
  for (const body of table.tBodies) {
    for (const row of body.rows) {
      let col = 0
      for (const cell of row.cells) {
        if (cell.colSpan === 1) cell.dataset.label = heads[col] === 'Actions' ? '' : heads[col] || ''
        col += cell.colSpan
      }
    }
  }
}

export default { mounted: label, updated: label }
