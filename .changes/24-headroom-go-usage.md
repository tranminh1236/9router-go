### Added
- Show Headroom Go savings on the Usage overview for the selected period, with estimated before and after tokens, total reduction, successful request count, and an empty-history state.
- Persist only aggregate Headroom stage measurements for successful Go gateway requests. Node traffic remains separate. The estimate uses gateway body bytes divided by four; it is not a provider token receipt or cache metric.
