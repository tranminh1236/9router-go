import { pushEscapeHandler } from './escapeStack'

interface Options {
  close: () => void
  initial?: string
}

const scopes: { node: HTMLElement; trigger: HTMLElement | null }[] = []
let originalOverflow = ''
const candidates = 'a[href], button, input, select, textarea, summary, [tabindex], [contenteditable="true"]'

function tabStops(node: HTMLElement): HTMLElement[] {
  return [...node.querySelectorAll<HTMLElement>(candidates)].filter(
    (el) => el.tabIndex >= 0 && !el.matches(':disabled') && !el.closest('[inert]') &&
      getComputedStyle(el).visibility === 'visible' && el.getClientRects().length > 0,
  )
}

export function modalFocus(node: HTMLElement, options: Options | null) {
  function activate(config: Options) {
    const trigger = document.activeElement instanceof HTMLElement && document.activeElement !== document.body
      ? document.activeElement : null
    const returnTargets = [trigger, ...scopes.map((scope) => scope.trigger).reverse()]
    if (scopes.length === 0) {
      originalOverflow = document.body.style.overflow
      document.body.style.overflow = 'hidden'
    }
    const scope = { node, trigger }
    scopes.push(scope)
    const onTop = () => scopes.at(-1) === scope
    const releaseEscape = pushEscapeHandler(config.close)

    function focusStart() {
      const stops = tabStops(node)
      const target = stops.find((el) => config.initial && el.matches(config.initial)) ?? stops[0] ?? node
      target.focus({ preventScroll: true })
    }

    function onFocus(event: FocusEvent) {
      if (onTop() && event.target instanceof Node && !node.contains(event.target)) focusStart()
    }

    function onTab(event: KeyboardEvent) {
      if (event.defaultPrevented || event.key !== 'Tab' || !onTop()) return
      const stops = tabStops(node)
      const index = stops.indexOf(document.activeElement as HTMLElement)
      if (index !== -1 && (event.shiftKey ? index > 0 : index < stops.length - 1)) return
      event.preventDefault()
      const target = (event.shiftKey ? stops.at(-1) : stops[0]) ?? node
      target.focus()
    }

    document.addEventListener('focusin', onFocus)
    document.addEventListener('keydown', onTab)
    const frame = requestAnimationFrame(() => { if (onTop()) focusStart() })
    return () => {
      cancelAnimationFrame(frame)
      const restore = onTop()
      scopes.splice(scopes.indexOf(scope), 1)
      releaseEscape()
      document.removeEventListener('focusin', onFocus)
      document.removeEventListener('keydown', onTab)
      if (scopes.length === 0) document.body.style.overflow = originalOverflow
      if (restore) queueMicrotask(() => {
        const parent = scopes.at(-1)?.node
        returnTargets.find((el) => el?.isConnected && (!parent || parent.contains(el)))
          ?.focus({ preventScroll: true })
      })
    }
  }

  let release = options ? activate(options) : undefined
  return {
    update(next: Options | null) {
      if (!next) {
        release?.()
        release = undefined
      } else if (!release) {
        release = activate(next)
      }
    },
    destroy() { release?.() },
  }
}
