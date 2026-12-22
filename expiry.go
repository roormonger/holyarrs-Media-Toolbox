package main

// HolyArrs gives a plugin page an address that works for ten minutes. After
// that any link on it shows HolyArrs' bare "this page has ended", so shortly
// before then the page says so itself and takes no more clicks.

// pageLife is how long after a plugin page is first shown that the card comes
// up, in milliseconds: a little inside HolyArrs' ten minutes.
const pageLife = (9*60 + 40) * 1000

// expiryScript draws the card. The frame's name keeps the time the address was
// first seen as the person moves between pages, beside the theme.
const expiryScript = `{{define "expiry"}}
;(function () {
	const token = (location.pathname.match(/plugin-page-files\/([^/]+)/) || [])[1]
	if (!token) return
	const kept = named()
	if (kept.pageToken !== token) { kept.pageToken = token; kept.pageSeen = Date.now(); window.name = JSON.stringify(kept) }
	const end = kept.pageSeen + {{.}}
	const show = () => {
		if (window.expired || !document.body) return
		window.expired = true
		const back = document.createElement('div')
		back.className = 'expired'
		back.setAttribute('role', 'alertdialog')
		back.setAttribute('aria-modal', 'true')
		back.setAttribute('aria-labelledby', 'expired-title')
		back.innerHTML = '<div class="card" tabindex="-1"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.6-6.4M21 3v5h-5"/></svg>' +
			'<h2 id="expired-title">This page has expired</h2><p>Refresh your browser to continue.</p>' +
			'<p class="note">HolyArrs keeps a plugin page open for 10 minutes. Jobs carry on running.</p></div>'
		for (const el of document.body.children) el.inert = true
		document.body.append(back)
		document.documentElement.style.overflow = 'hidden'
		if (document.hasFocus()) back.firstChild.focus()
	}
	// The clock is read again now and then: a hidden tab runs timers late.
	const check = () => { if (Date.now() >= end) show() }
	addEventListener('DOMContentLoaded', () => { check(); setTimeout(check, Math.max(end - Date.now(), 0) + 50); setInterval(check, 5000) })
	document.addEventListener('visibilitychange', check)
})()
{{end}}`
