Owner: designer; loads when a step works on a page it names.

# Machine load

- Load (`#/patrol/feature/machine/load`, the machine feature's `load` page): a line per CPU cluster, memory, swap,
  temperature and power over the last hour (`Spark`, a gap where a sample is missing) with its current value, then the
  processes now and of the worst minute, each row linking its item and step; the full command is a `Peek`. Each process
  row shows footprint and RSS, labelled; a footprint `top` could not read says `unreadable`; a row whose footprint
  passes `machine_swap_stop` is in `text-fail` and comes first; no samples is one `Empty` line. The head holds `Profile
  CPU`, with and without samples.
- The Power widget and the docker `Power` block carry one row with a CPU and a memory sparkline linking to Load, left
  out without samples.
