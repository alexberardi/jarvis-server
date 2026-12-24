import { useEffect } from 'react'
import { useLocation } from 'react-router-dom'

/** useScrollToHash brings the element the URL's #hash names into view (a link to a part of a screen). */
export function useScrollToHash() {
  const { hash } = useLocation()
  useEffect(() => {
    if (hash) document.getElementById(decodeURIComponent(hash.slice(1)))?.scrollIntoView?.()
  }, [hash])
}
