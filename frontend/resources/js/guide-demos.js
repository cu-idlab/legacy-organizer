// Animated demos of the steps in the archive guide. They are redrawn to look like the
// real websites, not recorded, so nobody's account is shown and a step can be corrected
// here when a website changes. Everything on screen is worked out from the current time,
// so a demo can be paused, stepped through, or saved as a video frame by frame.
//
// Each step has one or more "beats", and each beat has:
//   screen   which drawing to show
//   scroll   how far down the screen has scrolled by the end of the beat (optional)
//   target   what the pointer goes to and clicks (optional)
//   type     text that appears in the address bar after the click (optional)
//   address  what the address bar says from the start of the beat (optional)
//   on, off  what gains or loses the "on" class after the click (optional lists); an
//            element with a data-group takes it from the others in its group
//   length   how long the beat lasts, in milliseconds (optional)
//   picture  true if the printed step should show this beat; without it, a step is
//            printed with its last click (optional)
//
// "more" is extra help that is only in the printed steps (see guide-handout.js).
//
// The Google screens follow pictures of Google Takeout from May 2026, and the
// sign-in page as it was in December 2026.
const googleName = '<span class="g-name"><i>G</i><i>o</i><i>o</i><i>g</i><i>l</i><i>e</i></span>';

function googleProduct(name, description, color, ticked = true) {
	return `
		<div class="g-product">
			<span class="g-icon" style="background: ${color}">${name[0]}</span>
			<div><b>${name}</b><br><small>${description}</small></div>
			<span class="g-tick ${ticked ? 'on' : ''}"></span>
			<div class="g-chips"><span>Multiple formats</span></div>
		</div>`;
}

function googleSelect(id, label, value, choices) {
	return `
		<small>${label}</small>
		<div class="g-select g-select-${id}" data-el="${id}">
			${choices.map((choice, i) => `<span class="g-value ${choice === value ? 'on' : ''}" data-group="${id}-value" data-el="${id}-value-${i}">${choice}</span>`).join('')}
			<div class="g-menu" data-el="${id}-menu">${choices.map((choice, i) => `<div data-el="${id}-${i}">${choice}</div>`).join('')}</div>
		</div>`;
}

const archiveDemos = {
	google: {
		title: 'Get your copy from Google',
		covers: 'This covers Gmail, Google Photos, contacts, calendars, Drive and YouTube.',
		wait: 'Asking takes about 10 minutes. Google then needs from a few minutes to a few days. After that, you have about 7 days to download your copy.',
		screens: {
			email: `
				<div class="g-signin">
					${googleName}
					<h1>Sign in</h1>
					<p>Use your Google Account</p>
					<div class="g-field"><small>Email or phone</small>you@gmail.com</div>
					<div class="g-end"><span class="g-link">Create account</span><span class="g-square" data-el="email-next">Next</span></div>
				</div>`,
			password: `
				<div class="g-signin">
					${googleName}
					<h1>Welcome</h1>
					<p>you@gmail.com</p>
					<div class="g-field"><small>Enter your password</small>••••••••••</div>
					<div class="g-end"><span class="g-link">Forgot password?</span><span class="g-square" data-el="password-next">Next</span></div>
				</div>`,
			list: `
				<div class="g-bar">← &nbsp; Google Takeout</div>
				<div class="g-section g-stuck"><i>1</i>Select data to include<small>65 of 66 selected</small></div>
				<div class="demo-scroll">
					<div class="g-card">
						<div class="g-products"><b>Products</b><span class="g-link">Deselect all</span></div>
						${googleProduct('Access Log Activity', 'Collection of account activity logs', '#5f6368', false)}
						${googleProduct('Alerts', 'User Google Alerts subscriptions', '#f2a600')}
						${googleProduct('Calendar', 'Your calendar data', '#1a73e8')}
						${googleProduct('Contacts', 'Your contacts and their photos', '#1a73e8')}
						${googleProduct('Drive', 'Files that you own in Drive', '#188038')}
						${googleProduct('Google Photos', 'Your photos and videos from Google Photos', '#d93025')}
						${googleProduct('Mail', 'Messages and attachments in Gmail', '#d93025')}
						${googleProduct('YouTube and YouTube Music', 'Your videos, comments and history', '#d93025')}
						<div class="g-end g-foot"><span></span><span class="g-round" data-el="next">Next step</span></div>
					</div>
				</div>`,
			options: `
				<div class="g-bar">← &nbsp; Google Takeout</div>
				<div class="g-section g-stuck"><i>2</i>Choose file type, frequency &amp; destination</div>
				<div class="demo-scroll">
					<div class="g-card g-options">
						<b>Destination</b>
						${googleSelect('send', 'Transfer to:', 'Send download link via email', ['Send download link via email', 'Add to Drive', 'Add to Dropbox', 'Add to Box'])}
						<b>Frequency</b>
						<div class="g-radio" data-group="often" data-el="once">Export once<br><small>1 export</small></div>
						<div class="g-radio" data-group="often">Export every 2 months for 1 year<br><small>6 exports</small></div>
						<b>File type &amp; size</b>
						${googleSelect('type', 'File type:', '.zip', ['.zip', '.tgz'])}
						<small>Zip files can be opened on almost any computer</small>
						${googleSelect('size', 'File size:', '2 GB', ['1 GB', '2 GB', '4 GB', '10 GB', '50 GB'])}
						<div class="g-end g-foot"><span></span><span class="g-round" data-el="create">Create export</span></div>
					</div>
				</div>`,
			progress: `
				<div class="g-bar">← &nbsp; Google Takeout</div>
				<div class="demo-scroll">
					<div class="g-card g-done">
						<div class="g-section"><i>✓</i>Select data to include<small>65 of 66 selected</small></div>
						<div class="g-section"><i>✓</i>Choose file type, frequency &amp; destination</div>
					</div>
					<div class="g-card g-progress">
						<b>Export progress</b>
						<p>Google is creating a copy of your data.<br>This process can take a long time (possibly hours or days) to complete. You’ll receive an email when your export is done.</p>
					</div>
				</div>`,
			mail: `
				<div class="g-mail">
					<h1>Your Google data is ready to download</h1>
					<p><b>Google Takeout</b> <small>&lt;noreply@google.com&gt;<br>to me</small></p>
					<div class="g-letter">
						${googleName}
						<h1>Your account, your data.</h1>
						<p>We’ve finished creating a copy of the Google data you requested.</p>
						<span class="g-square" data-el="manage">Manage Google Takeout request</span>
					</div>
				</div>`,
			files: `
				<div class="g-bar">← &nbsp; Google Takeout</div>
				<div class="g-shade"></div>
				<div class="g-dialog">
					<h1>Download data</h1>
					<div>Part 1 of 2<span class="g-download" data-el="file-1">Download</span></div>
					<div>Part 2 of 2<span class="g-download" data-el="file-2">Download</span></div>
				</div>`
		},
		steps: [
			{ n: 1, caption: 'Go to takeout.google.com', more: 'Open the web browser that you normally use. Click in the long box at the very top, type takeout.google.com and press Enter.', beats: [
				{ screen: 'blank', target: 'address', type: 'takeout.google.com' }
			] },
			{ n: 1, caption: 'Sign in with your own account', more: 'Type your email address and click “Next”. Then type your password and click “Next” again. Google may send a code to your phone. Type it in when you are asked.', beats: [
				{ screen: 'email', target: 'email-next', length: 4000, picture: true },
				{ screen: 'password', target: 'password-next', length: 4000 }
			] },
			{ n: 2, caption: 'Most boxes are already checked. Leave them as they are.', more: 'You will see a long list of everything Google keeps for you. There is nothing to change here.', beats: [
				{ screen: 'list' }
			] },
			{ n: 3, caption: 'Scroll to the bottom and click “Next step”', more: 'The list is long, so keep going until you reach the end of it.', beats: [
				{ screen: 'list', scroll: 745, target: 'next' }
			] },
			{ n: 4, caption: 'Under “Transfer to”, choose “Send download link via email”', more: 'Click the box under “Transfer to”. A short list opens. Click the first line in it. This may already be chosen.', beats: [
				{ screen: 'options', target: 'send', on: ['send-menu'], length: 3900 },
				{ screen: 'options', target: 'send-0', on: ['send-value-0'], off: ['send-menu'], length: 4800 }
			] },
			{ n: 5, caption: 'Choose “Export once”', more: 'Click the small circle beside it.', beats: [
				{ screen: 'options', target: 'once', on: ['once'] }
			] },
			{ n: 6, caption: 'For file type, choose “.zip”', more: 'Click the box under “File type” and choose “.zip”. This may already be chosen.', beats: [
				{ screen: 'options', scroll: 230, target: 'type', on: ['type-menu'], length: 3900 },
				{ screen: 'options', scroll: 230, target: 'type-0', on: ['type-value-0'], off: ['type-menu'], length: 4800 }
			] },
			{ n: 7, caption: 'For file size, choose “50 GB”', more: 'Click the box under “File size” and choose “50 GB”. This keeps your photos and albums together in fewer files.', beats: [
				{ screen: 'options', scroll: 437, target: 'size', on: ['size-menu'], length: 3900 },
				{ screen: 'options', scroll: 437, target: 'size-4', on: ['size-value-4'], off: ['size-menu'], length: 4800 }
			] },
			{ n: 8, caption: 'Click “Create export”', more: 'Google now starts making your copy. You may be asked for your password again. When the page says “Export progress”, you can close it.', beats: [
				{ screen: 'options', scroll: 437, target: 'create', length: 4000 },
				{ screen: 'progress', length: 3500 }
			] },
			{ n: 1, part: 'Download it', caption: 'Later, click the blue button in Google’s email', more: 'The email can take from a few minutes to a few days. The button may say “Manage Google Takeout request” or “Download archive”. Only click it if you asked for a copy yourself.', beats: [
				{ screen: 'mail', address: 'Your email', target: 'manage' }
			] },
			{ n: 2, part: 'Download it', caption: 'Download every file. There may be more than one.', more: 'You have about 7 days. Click “Download” beside every part, and wait for each one to finish.', beats: [
				{ screen: 'files', address: 'takeout.google.com', target: 'file-1', on: ['file-1'], length: 4000 },
				{ screen: 'files', target: 'file-2', on: ['file-2'] }
			] }
		]
	}
};

// Facebook and Instagram share one set of export screens, called Meta Account (or
// Accounts Center on some accounts). These follow pictures from September and November
// 2026. The choices inside "Confirm your export" follow written descriptions of them.
const facebookLogo = '<span class="m-logo">f</span>';
const metaLogo = '<span class="m-meta"><i>∞</i> Meta</span>';

function metaLogin(logo, title) {
	return `
		<div class="m-login">
			${logo}
			<b>${title}</b>
			<div class="m-field"><small>Email or mobile number</small>you@example.com</div>
			<div class="m-field"><small>Password</small>••••••••••</div>
			<div class="m-button" data-el="login">Log in</div>
			<b><small>Forgot password?</small></b>
		</div>`;
}

function metaRows(rows) {
	return `<div class="m-rows">${rows.map(([name, id, detail]) => `
		<div ${id ? `data-el="${id}"` : ''}><span>${name}${detail ? `<small>${detail}</small>` : ''}</span><i>›</i></div>`).join('')}</div>`;
}

// the settings page of Facebook or Instagram, where Meta Account is the first thing in the list
function metaSettings(items) {
	return `
		<div class="m-settings">
			<div class="m-side">
				<h1>Settings</h1>
				<div class="m-account" data-el="account">
					${metaLogo}
					<b>Meta Account</b>
					<small>Password, security, personal details, ad preferences</small>
				</div>
				${items.map(item => `<p>${item}</p>`).join('')}
			</div>
			<div class="m-empty"></div>
		</div>`;
}

function metaAccount(selected, main, dialog = '') {
	const sections = ['Home', 'Login and security', 'Cross-profile experiences', 'Your information and permissions', 'Ad preferences', 'Meta Pay', 'Manage account'];
	return `
		<div class="m-settings">
			<div class="m-side">
				${metaLogo}
				<h1>Meta Account</h1>
				${sections.map((name, i) => `<p class="${i === selected ? 'm-selected' : ''}" ${i === 3 ? 'data-el="permissions"' : ''}>${name}</p>`).join('')}
			</div>
			<div class="m-main">${main}</div>
		</div>
		${dialog ? `<div class="g-shade"></div><div class="m-dialog"><div class="m-close">✕</div>${dialog}</div>` : ''}`;
}

// a list where one thing can be chosen, with a Save button under it
function metaChoices(title, id, value, choices) {
	return `
		<div class="demo-scroll">
			<h1>${title}</h1>
			<div class="m-rows">${choices.map((choice, i) => `
				<div class="m-choice ${choice[0] === value ? 'on' : ''}" data-group="${id}" data-el="${id}-${i}"><span>${choice[0]}${choice[1] ? `<small>${choice[1]}</small>` : ''}</span></div>`).join('')}</div>
			<div class="m-button" data-el="${id}-save">Save</div>
		</div>`;
}

// what is chosen now, shown under the name of the setting
function metaValues(id, before, after) {
	return `<em class="g-value on" data-group="${id}-value">${before}</em><em class="g-value" data-group="${id}-value" data-el="${id}-value">${after}</em>`;
}

function metaExport(company, wayBack) {
	const permissions = `
		<h1>Your information and permissions</h1>
		${metaRows([['Export your information', 'export'], ['Access your information'], ['Search history'], ['Your activity off Meta technologies'], ['Manage contacts']])}`;
	const over = dialog => metaAccount(3, permissions, dialog);
	const about = `
		<h1>Export your information</h1>
		<p>You can export a copy of your information to an external service, or export it to your device. Available information includes content and info you’ve shared, your activity and info we collect.</p>`;
	return {
		screens: {
			account: metaAccount(0, `<h1>Home</h1>${metaRows([['Profiles', '', `Your name · ${company}`], ['Personal details'], ['Password and security']])}`),
			permissions: metaAccount(3, permissions),
			create: over(`${about}<div class="m-button" data-el="create">Create export</div>`),
			profile: over(`
				<h1>Choose a profile</h1>
				<p>Select a profile to export your information</p>
				${metaRows([['<b>Your name</b>', 'profile', company]])}`),
			where: over(`
				<h1>Choose where to export</h1>
				<p>You can export info to your device or to an external service.</p>
				${metaRows([['Export to device', 'device'], ['Export to external service']])}`),
			confirm: over(`
				<div class="demo-scroll">
					<h1>Confirm your export</h1>
					${metaRows([
						['Customize information', 'information', 'All available information'],
						['Date range', 'date', metaValues('date', 'Last year', 'All time')],
						['Format', 'format', metaValues('format', 'HTML', 'JSON')],
						['Media quality', 'quality', metaValues('quality', 'Medium quality', 'Higher quality')],
						['Notify', '', 'you@example.com']
					])}
					<div class="m-button" data-el="start">Start export</div>
				</div>`),
			dates: over(metaChoices('Date range', 'dates', 'Last year', [['Last week'], ['Last month'], ['Last 3 months'], ['Last 6 months'], ['Last year'], ['Last 3 years'], ['All time', 'May take longer to export'], ['Custom']])),
			formats: over(metaChoices('Format', 'formats', 'HTML', [['HTML', 'Easily view your data offline on your computer'], ['JSON', 'Import your data into another site or app']])),
			qualities: over(metaChoices('Media quality', 'qualities', 'Medium quality', [['Higher quality'], ['Medium quality'], ['Lower quality']])),
			requested: over(`
				${about}<div class="m-button">Create export</div>
				<div class="m-ready"><b>Requested</b><small>Your information is being prepared for export.</small></div>`),
			ready: over(`
				<div class="demo-scroll">
					${about}<div class="m-button">Create export</div>
					<div class="m-tabs"><b>Current activity</b><span>Past activity</span></div>
					<div class="m-ready">
						<b>Available downloads</b>
						<small>You’ll have 4 days to download files to your device.</small>
						<div class="m-file">Your name · ${company}<small>Export to device · JSON</small>
							<div><span class="g-download" data-el="download">Download</span><span class="g-download">Cancel</span></div>
						</div>
					</div>
				</div>`)
		},
		steps: [
			{ n: 3, caption: 'Click “Meta Account”. Yours may say “Accounts Center”.', more: 'It is in a box on the left side of the page. Both names lead to the same place.', beats: [
				{ screen: 'settings', target: 'account' }
			] },
			{ n: 3, caption: 'Click “Your information and permissions”', more: 'It is in the list on the left.', beats: [
				{ screen: 'account', target: 'permissions' }
			] },
			{ n: 4, caption: 'Click “Export your information”', more: 'It is a line in the list. Some screens say “Download your information” instead.', beats: [
				{ screen: 'permissions', target: 'export', length: 4500 }
			] },
			{ n: 4, caption: 'Click “Create export”', more: 'A small window opens, with a blue “Create export” button in it.', beats: [
				{ screen: 'create', target: 'create', length: 4500 }
			] },
			{ n: 5, caption: `Choose your ${company} profile`, more: 'Click the line with your name on it. If you see a “Next” button, click that too.', beats: [
				{ screen: 'profile', target: 'profile' }
			] },
			{ n: 6, caption: 'Choose “Export to device”', more: 'This means your copy is saved on your own computer.', beats: [
				{ screen: 'where', target: 'device' }
			] },
			{ n: 7, caption: 'Keep all available information', more: 'The next window has four settings to check. The first is “Customize information”. It should say “All available information”. If it does, leave it alone.', beats: [
				{ screen: 'confirm', length: 4000 }
			] },
			{ n: 7, caption: 'Change the date range to “All time”, then click “Save”', more: 'Click “Date range”. Scroll down the list, click “All time”, and click “Save”. If you skip this, you only get the last year.', beats: [
				{ screen: 'confirm', target: 'date', length: 4000 },
				{ screen: 'dates', scroll: 205, target: 'dates-6', on: ['dates-6'], length: 4000 },
				{ screen: 'dates', scroll: 205, target: 'dates-save', on: ['date-value'], length: 4000 }
			] },
			{ n: 7, caption: 'Change the format to “JSON”, then click “Save”', more: 'Click “Format”, click “JSON”, and click “Save”. JSON is the kind of file that keeps the most detail. If your copy has already come as HTML, keep it. The Legacy Organizer can read that too.', beats: [
				{ screen: 'confirm', target: 'format', length: 4000 },
				{ screen: 'formats', target: 'formats-1', on: ['formats-1'], length: 4000 },
				{ screen: 'formats', target: 'formats-save', on: ['format-value'], length: 4000 }
			] },
			{ n: 7, caption: 'Change the media quality to “Higher quality”', more: 'Click “Media quality”, click “Higher quality”, and click “Save”. This gives you the best version of your photos and videos.', beats: [
				{ screen: 'confirm', target: 'quality', length: 4000 },
				{ screen: 'qualities', target: 'qualities-0', on: ['qualities-0'], length: 4000 },
				{ screen: 'qualities', target: 'qualities-save', on: ['quality-value'], length: 4000 }
			] },
			{ n: 8, caption: 'Click “Start export”', more: `${company} now starts making your copy. You may be asked for your password again. After that, you can close the page.`, beats: [
				{ screen: 'confirm', scroll: 130, target: 'start', length: 4500 },
				{ screen: 'requested', length: 3500 }
			] },
			{ n: 1, part: 'Download it', caption: 'Later, go back to “Export your information”', more: `${company} sends you a message when your copy is ready. Sign in again and take the same path as before: ${wayBack}, “Meta Account”, “Your information and permissions”, “Export your information”.`, beats: [
				{ screen: 'permissions', target: 'export' }
			] },
			{ n: 2, part: 'Download it', caption: 'Download every file within four days', more: 'Look under “Available downloads”. Click “Download” beside every file, and wait for each one to finish. If the four days have passed, nothing is lost. Just ask again.', beats: [
				{ screen: 'ready', scroll: 185, target: 'download', on: ['download'] }
			] }
		]
	};
}

const facebookExport = metaExport('Facebook', 'your picture, “Settings & privacy”, “Settings”');
archiveDemos.facebook = {
	title: 'Get your copy from Facebook',
	covers: 'This covers your posts, photos, videos, comments and ordinary messages. Private Messenger chats need separate steps.',
	wait: 'Asking takes about 10 minutes. Facebook then needs from a few hours to a day, sometimes longer. After that, you only have 4 days to download your copy.',
	write: 'My Facebook username. You will need it later. Open your own Facebook profile and look in the long box at the top. Your username is the part after “facebook.com/”.',
	screens: {
		login: metaLogin(facebookLogo, 'Log into Facebook'),
		home: `
			<div class="f-bar">${facebookLogo}<span class="f-search">Search Facebook</span><span class="f-round">✉</span><span class="f-round">🔔</span><span class="m-face" data-el="face">Y</span></div>
			<div class="f-feed">
				<div class="f-post"><span class="m-face">Y</span><span class="f-search">What’s on your mind?</span></div>
				<div class="f-post f-lines"><span></span><span></span></div>
			</div>
			<div class="m-menu" data-el="menu">
				<b>Your name</b>
				<div data-el="privacy">Settings &amp; privacy<i>›</i></div>
				<div>Help &amp; support<i>›</i></div>
				<div>Display &amp; accessibility<i>›</i></div>
				<div>Give feedback</div>
				<div>Log out</div>
			</div>
			<div class="m-menu" data-el="privacy-menu">
				<b>← &nbsp;Settings &amp; privacy</b>
				<div data-el="settings">Settings</div>
				<div>Language</div>
				<div>Privacy Checkup</div>
				<div>Privacy Center</div>
				<div>Activity log</div>
			</div>`,
		settings: metaSettings(['Default audience settings', 'Notifications', 'Dark mode']),
		...facebookExport.screens
	},
	steps: [
		{ n: 1, caption: 'Go to facebook.com and sign in', more: 'Open the web browser that you normally use. Click in the long box at the very top, type facebook.com and press Enter. Then type your email address and password, and click “Log in”. You may be sent a code to type in.', beats: [
			{ screen: 'blank', target: 'address', type: 'facebook.com' },
			{ screen: 'login', target: 'login', length: 4000 }
		] },
		{ n: 2, caption: 'Click your picture in the top right corner', more: 'It is a small circle. A list opens when you click it.', beats: [
			{ screen: 'home', target: 'face', on: ['menu'], length: 4500 }
		] },
		{ n: 2, caption: 'Click “Settings & privacy”', more: 'It is in the list that has just opened.', beats: [
			{ screen: 'home', target: 'privacy', on: ['privacy-menu'], off: ['menu'], length: 4500 }
		] },
		{ n: 2, caption: 'Click “Settings”', more: 'It is the first line of the next list.', beats: [
			{ screen: 'home', target: 'settings', length: 4500 }
		] },
		...facebookExport.steps
	]
};

const instagramExport = metaExport('Instagram', '“More”, “Settings”');
archiveDemos.instagram = {
	title: 'Get your copy from Instagram',
	covers: 'This covers your posts, stories, comments and direct messages.',
	wait: 'Asking takes about 10 minutes. Instagram then needs from a few minutes to 30 days. After that, you only have 4 days to download your copy.',
	screens: {
		login: metaLogin('<span class="i-name">Instagram</span>', 'Log into Instagram'),
		home: `
			<div class="i-side">
				<span class="i-name">Instagram</span>
				${['Home', 'Search', 'Explore', 'Messages', 'Create', 'Profile'].map(name => `<p>${name}</p>`).join('')}
				<p data-el="more">☰ &nbsp;More</p>
			</div>
			<div class="i-post"><p><span class="m-face">A</span> A friend</p><div></div></div>
			<div class="m-menu i-menu" data-el="menu">
				<div data-el="settings">Settings</div>
				<div>Your activity</div>
				<div>Saved</div>
				<div>Switch appearance</div>
				<div>Log out</div>
			</div>`,
		settings: metaSettings(['Edit profile', 'Notifications', 'Account privacy']),
		...instagramExport.screens
	},
	steps: [
		{ n: 1, caption: 'Go to instagram.com and sign in', more: 'Open the web browser that you normally use. Click in the long box at the very top, type instagram.com and press Enter. Then type your email address and password, and click “Log in”. You may be sent a code to type in.', beats: [
			{ screen: 'blank', target: 'address', type: 'instagram.com' },
			{ screen: 'login', target: 'login', length: 4000 }
		] },
		{ n: 2, caption: 'Click “More” at the bottom left', more: 'A list opens when you click it.', beats: [
			{ screen: 'home', target: 'more', on: ['menu'], length: 4500 }
		] },
		{ n: 2, caption: 'Click “Settings”', more: 'It is in the list that has just opened.', beats: [
			{ screen: 'home', target: 'settings', length: 4500 }
		] },
		...instagramExport.steps
	]
};

// The sign-in page is messenger.com's as it was in December 2026. No pictures could be
// found of the rest, so those screens are drawn from written descriptions of the steps.
function messengerDialog(title, rows) {
	return `
		${messengerChats()}
		<div class="g-shade"></div>
		<div class="m-dialog"><div class="m-close">✕</div><h1>${title}</h1>${rows}</div>`;
}

function messengerChats() {
	return `
		<div class="s-page">
			<div class="s-rail"><span class="s-logo">⚡</span><span class="m-face" data-el="face">Y</span></div>
			<div class="s-list">
				<h1>Chats</h1>
				${[['A', 'A friend', 'See you on Sunday!'], ['C', 'Cousin', 'Thank you for the photos'], ['N', 'Neighbor', 'You: Sounds good']].map(([letter, name, text]) => `
					<div><span class="m-face">${letter}</span><span>${name}<small>${text}</small></span></div>`).join('')}
			</div>
			<div class="s-chat"><span>Did you find the old pictures?</span><span class="s-mine">Yes, all of them!</span></div>
		</div>`;
}

archiveDemos.messenger = {
	part: 'Get your private Messenger chats',
	title: 'Get your private Messenger chats',
	covers: 'Many newer Messenger chats are locked with extra privacy, called end-to-end encryption. Facebook leaves them out of your Facebook copy, so they need these separate steps.',
	wait: 'This takes about 10 minutes. There is no long wait, but keep the page open until the file has downloaded.',
	warning: 'Facebook is reported to be closing messenger.com, so you may be sent to facebook.com instead. Most of these pictures are a best guess, so your screens may look quite different. If you cannot find these choices, skip these steps and tell the clinic.',
	screens: {
		login: `
			<div class="s-login">
				<div>
					<div class="s-title">A place for meaningful conversations</div>
					<div class="s-field">you@example.com</div>
					<div class="s-field">••••••••••</div>
					<div class="m-button" data-el="login">Log in</div>
				</div>
				<div class="s-chat"><span>Hey! Hope you’re having an awesome birthday!</span><span class="s-mine">Thanks!! Took the day off</span></div>
			</div>`,
		chats: `
			${messengerChats()}
			<div class="m-menu s-menu" data-el="menu">
				<div>Preferences</div>
				<div data-el="privacy">Privacy &amp; safety</div>
				<div>Help</div>
				<div>Log out</div>
			</div>`,
		privacy: messengerDialog('Privacy &amp; safety', metaRows([['End-to-end encrypted chats', 'encrypted'], ['Message delivery'], ['Blocked accounts']])),
		encrypted: messengerDialog('End-to-end encrypted chats', metaRows([['Message storage', 'storage'], ['Security alerts']])),
		storage: messengerDialog('Message storage', `<p>Manage secure storage</p>${metaRows([['Change PIN'], ['Download secure storage data', 'data']])}`),
		download: messengerDialog('Download secure storage data', '<p>Download a copy of your end-to-end encrypted chats.</p><div class="m-button" data-el="download">Download file</div>'),
		waiting: messengerDialog('Download secure storage data', '<p>Preparing your file. Keep this page open.</p><div class="s-progress"><span></span></div>')
	},
	steps: [
		{ n: 1, caption: 'Go to messenger.com and sign in', more: 'Open the web browser that you normally use. Click in the long box at the very top, type messenger.com and press Enter. Then type your email address and password, and click “Log in”. You may be sent a code to type in.', beats: [
			{ screen: 'blank', target: 'address', type: 'messenger.com' },
			{ screen: 'login', target: 'login', length: 4000 }
		] },
		{ n: 2, caption: 'Click your picture', more: 'It is a small circle. A list opens when you click it.', beats: [
			{ screen: 'chats', target: 'face', on: ['menu'], length: 4500 }
		] },
		{ n: 2, caption: 'Click “Privacy & safety”', more: 'It is in the list that has just opened.', beats: [
			{ screen: 'chats', target: 'privacy', length: 4500 }
		] },
		{ n: 2, caption: 'Click “End-to-end encrypted chats”', beats: [
			{ screen: 'privacy', target: 'encrypted' }
		] },
		{ n: 3, caption: 'Click “Message storage”', beats: [
			{ screen: 'encrypted', target: 'storage' }
		] },
		{ n: 3, caption: 'Click “Download secure storage data”', beats: [
			{ screen: 'storage', target: 'data' }
		] },
		{ n: 4, caption: 'Click “Download file”', more: 'You may be asked for your password or your Messenger PIN. The PIN is a short number you may have chosen for Messenger.', beats: [
			{ screen: 'download', target: 'download' }
		] },
		{ n: 5, caption: 'Keep the page open until the file has downloaded', more: 'Then keep the file somewhere safe. The Legacy Organizer cannot read it yet, but it is still your copy.', beats: [
			{ screen: 'waiting' }
		] }
	]
};

// The Apple screens follow pictures of Apple's Data & Privacy pages from December 2025,
// and the sign-in page as it was in December 2026.
const appleLogo = '<svg class="a-logo" viewBox="0 0 24 24"><path d="M12.152 6.896c-.948 0-2.415-1.078-3.96-1.04-2.04.027-3.91 1.183-4.961 3.014-2.117 3.675-.546 9.103 1.519 12.09 1.013 1.454 2.208 3.09 3.792 3.039 1.52-.065 2.09-.987 3.935-.987 1.831 0 2.35.987 3.96.948 1.637-.026 2.676-1.48 3.676-2.948 1.156-1.688 1.636-3.325 1.662-3.415-.039-.013-3.182-1.221-3.22-4.857-.026-3.04 2.48-4.494 2.597-4.559-1.429-2.09-3.623-2.324-4.39-2.376-2-.156-3.675 1.09-4.61 1.09zM15.53 3.83c.843-1.012 1.4-2.427 1.245-3.83-1.207.052-2.662.805-3.532 1.818-.78.896-1.454 2.338-1.273 3.714 1.338.104 2.715-.688 3.559-1.701"/></svg>';

function appleBar(right = 'Sign Out') {
	return `
		<div class="a-bar">${appleLogo}${['Store', 'Mac', 'iPad', 'iPhone', 'Watch', 'AirPods', 'Support'].map(name => `<span>${name}</span>`).join('')}</div>
		<div class="a-title"><b>Data &amp; Privacy</b><small>${right}</small></div>`;
}

function appleItem(name, color, id) {
	return `<div class="a-item"><span class="g-icon" style="background: ${color}">${name.replace('iCloud ', '')[0]}</span><span>${name}</span><span class="g-tick" ${id ? `data-el="${id}"` : ''}></span></div>`;
}

function appleSignIn(label, value, id) {
	return `
		${appleBar('Sign In')}
		<div class="a-signin">
			<svg class="a-lock" viewBox="0 0 24 24"><path d="M7 10V8a5 5 0 0 1 10 0v2h.5A1.5 1.5 0 0 1 19 11.5v7a1.5 1.5 0 0 1-1.5 1.5h-11A1.5 1.5 0 0 1 5 18.5v-7A1.5 1.5 0 0 1 6.500 10zm2 0h6V8a3 3 0 0 0-6 0z"/></svg>
			<p>Sign in with your Apple Account</p>
			<div class="m-field"><small>${label}</small>${value}</div>
			<div class="a-button" data-el="${id}">Continue</div>
		</div>`;
}

const appleSizes = ['1 GB', '2 GB', '5 GB', '10 GB', '25 GB'];
archiveDemos.apple = {
	title: 'Get your copy from Apple',
	covers: 'This covers what is stored in iCloud: photos, contacts, calendars, notes, mail and files. Photos that are only on your iPhone are not included.',
	wait: 'Asking takes about 10 minutes. Apple then needs up to 7 days. After that, you have 14 days to download your copy.',
	warning: 'Text messages are not included. Keep your iPhone, and do not erase it, until you have talked to the clinic about saving them.',
	screens: {
		email: appleSignIn('Email or Phone Number', 'you@icloud.com', 'email-next'),
		password: appleSignIn('Password', '••••••••••', 'password-next'),
		manage: `
			${appleBar()}
			<div class="a-page">
				<h1>Manage your data</h1>
				<b>Get a copy of your data</b>
				<p>Download a copy of your data from Apple apps and services, which may include purchase or app usage history, and data you store with Apple.<br><span class="a-link" data-el="request">Request a copy of your data ›</span></p>
				<b>Transfer a copy of your data</b>
				<p>You can transfer a copy of your data to another participating service.<br><span class="a-link">Request to transfer a copy of your data ›</span></p>
			</div>`,
		list: `
			${appleBar()}
			<div class="a-clip"><div class="demo-scroll a-page">
				<h1>Choose the data you want to download</h1>
				<p>Select the data you’d like to download, and we’ll prepare a copy for you. This process may take up to seven days.</p>
				<div class="a-list">
					${appleItem('App install and push notification activity', '#1d8cf0')}
					${appleItem('Apple Media Services information', '#1d8cf0')}
					${appleItem('Apple Account and device information', '#2f6fe0')}
					${appleItem('iCloud Bookmarks and Reading List', '#2f86d6')}
					${appleItem('iCloud Calendars and Reminders', '#d93025', 'calendars')}
					${appleItem('iCloud Contacts', '#8a8a8e', 'contacts')}
					${appleItem('iCloud Notes', '#d9a400', 'notes')}
					${appleItem('Maps', '#34a853')}
					${appleItem('Other data', '#8a8a8e')}
				</div>
				<div class="a-large"><b>The following items may be large and take a long time to download.</b><span class="a-gray" data-el="all">Select all</span></div>
				<div class="a-list">
					${appleItem('iCloud Drive files and documents', '#2f9bf0', 'drive')}
					${appleItem('iCloud Mail', '#2f86f0', 'mail')}
					${appleItem('iCloud Photos', '#e0568a', 'photos')}
				</div>
				<div class="a-buttons"><span class="a-gray">Back</span><span class="a-button" data-el="continue">Continue</span></div>
			</div></div>`,
		size: `
			${appleBar()}
			<div class="a-clip"><div class="demo-scroll a-page">
				<h1>Choose a maximum file size.</h1>
				<p>Choose a maximum file size that is most convenient for you to download. We’ll divide your data into files of this size or smaller.</p>
				<div class="g-select a-select" data-el="size">
					<small>File Size</small>
					${appleSizes.map((size, i) => `<span class="g-value ${i ? '' : 'on'}" data-group="size-value" data-el="size-value-${i}">${size}</span>`).join('')}
					<div class="g-menu" data-el="size-menu">${appleSizes.map((size, i) => `<div data-el="size-${i}">${size}</div>`).join('')}</div>
				</div>
				<p>Review your selections:</p>
				<div class="a-review"><b>6 apps and services</b><br><small>iCloud Calendars and Reminders, iCloud Contacts, iCloud Notes, iCloud Drive files and documents, iCloud Mail, iCloud Photos</small></div>
				<div class="a-buttons"><span class="a-gray">Back</span><span class="a-button" data-el="complete">Complete request</span></div>
			</div></div>`,
		thanks: `
			${appleBar()}
			<div class="a-page">
				<h1>Thank you. We are preparing your data.</h1>
				<p>When your data is ready we will notify you at <b>you@icloud.com</b>.</p>
				<p>As a reminder, this process can take up to seven days. To ensure the security of your data, we use this time to verify that the request was made by you.</p>
			</div>`,
		files: `
			${appleBar()}
			<div class="a-page">
				<h1>Download your data</h1>
				<div class="a-list">
					${[['iCloud Photos', '#e0568a', '18.2 GB', 'file-1'], ['iCloud Mail', '#2f86f0', '1.4 GB', 'file-2'], ['iCloud Contacts', '#8a8a8e', '212 KB'], ['iCloud Notes', '#d9a400', '38 MB'], ['iCloud Drive files and documents', '#2f9bf0', '3.6 GB']].map(([name, color, size, id]) => `
						<div class="a-item"><span class="g-icon" style="background: ${color}">${name[7]}</span><span>${name}</span><span class="a-size">${size}</span><span class="a-down" ${id ? `data-el="${id}"` : ''}>↓</span></div>`).join('')}
				</div>
			</div>`
	},
	steps: [
		{ n: 1, caption: 'Go to privacy.apple.com', more: 'Open the web browser that you normally use. Click in the long box at the very top, type privacy.apple.com and press Enter.', beats: [
			{ screen: 'blank', target: 'address', type: 'privacy.apple.com' }
		] },
		{ n: 1, caption: 'Sign in with your Apple Account', more: 'This is the email address and password you use for iCloud or the App Store. Apple may send a code to your iPhone. Type it in when you are asked.', beats: [
			{ screen: 'email', target: 'email-next', length: 4000, picture: true },
			{ screen: 'password', target: 'password-next', length: 4000 }
		] },
		{ n: 2, caption: 'Click “Request a copy of your data”', more: 'It is the blue line under “Get a copy of your data”.', beats: [
			{ screen: 'manage', target: 'request' }
		] },
		{ n: 3, caption: 'Check iCloud Calendars, Contacts and Notes', more: 'Scroll down the list. Click the small box at the end of each of these three lines. You can also check your Apple Account information.', beats: [
			{ screen: 'list', scroll: 250, target: 'calendars', on: ['calendars'], length: 3900 },
			{ screen: 'list', scroll: 250, target: 'contacts', on: ['contacts'], length: 3700 },
			{ screen: 'list', scroll: 250, target: 'notes', on: ['notes'], length: 3900 }
		] },
		{ n: 4, caption: 'Click “Select all” to add Drive, Mail and Photos', more: 'Scroll to the list of items that may be large. The “Select all” button beside it checks iCloud Drive, iCloud Mail and iCloud Photos for you.', beats: [
			{ screen: 'list', scroll: 500, target: 'all', on: ['drive', 'mail', 'photos'] }
		] },
		{ n: 5, caption: 'Click “Continue”', more: 'It is the blue button at the bottom.', beats: [
			{ screen: 'list', scroll: 500, target: 'continue', length: 4500 }
		] },
		{ n: 6, caption: 'Choose the largest file size', more: 'Click the box under “Choose a maximum file size” and choose the last line, such as “25 GB”. This gives you fewer files to download.', beats: [
			{ screen: 'size', scroll: 70, target: 'size', on: ['size-menu'], length: 3900 },
			{ screen: 'size', scroll: 70, target: 'size-4', on: ['size-value-4'], off: ['size-menu'], length: 4800 }
		] },
		{ n: 7, caption: 'Click “Complete request”', more: 'Apple now starts making your copy. When the page says “Thank you”, you can close it.', beats: [
			{ screen: 'size', scroll: 170, target: 'complete', length: 4500 },
			{ screen: 'thanks', length: 4000 }
		] },
		{ n: 1, part: 'Download it', caption: 'When it is ready, go back to privacy.apple.com', more: 'Apple tells you when your copy is ready. Type privacy.apple.com in the long box at the top again, and sign in as before.', beats: [
			{ screen: 'blank', address: '', target: 'address', type: 'privacy.apple.com' }
		] },
		{ n: 2, part: 'Download it', caption: 'Download every file within 14 days', more: 'Click the small round arrow at the end of every line, and wait for each file to finish.', beats: [
			{ screen: 'files', target: 'file-1', on: ['file-1'], length: 4000 },
			{ screen: 'files', target: 'file-2', on: ['file-2'] }
		] }
	]
};

class ArchiveDemo {
	// times within a beat, in milliseconds
	static beatLength = 5500;
	static moveStart = 1400;
	static moveEnd = 2800;
	static click = 3100;
	static typeLength = 1300;

	constructor(container, demo) {
		this.demo = demo;
		this.time = 0;
		this.length = 0;
		this.beats = demo.steps.flatMap((step, stepIndex) => step.beats.map(beat => {
			const start = this.length;
			this.length += beat.length || ArchiveDemo.beatLength;
			return { ...beat, step, stepIndex, start, end: this.length };
		}));
		this.reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;

		container.innerHTML = `
			<div class="demo-frame">
				<div class="demo-stage" aria-hidden="true">
					<div class="demo-address"><span data-el="address"></span></div>
					<div class="demo-view">
						<div class="demo-screen" data-screen="blank"></div>
						${Object.entries(demo.screens).map(([name, html]) => `<div class="demo-screen" data-screen="${name}">${html}</div>`).join('')}
					</div>
					<div class="demo-note">Made for this guide. Your screen may look a little different.</div>
					<div class="demo-caption"><span class="demo-number"></span><span class="demo-caption-text"></span></div>
					<div class="demo-ripple"></div>
					<svg class="demo-pointer" viewBox="0 0 24 24"><path d="M4 2l15 12h-7l4 7.5l-3 1.5l-4 -7.7l-5 4.7z"/></svg>
				</div>
			</div>
			<div class="demo-controls">
				<button type="button" class="btn btn-primary" data-demo="play">Play</button>
				<button type="button" class="btn" data-demo="back">Previous step</button>
				<button type="button" class="btn" data-demo="next">Next step</button>
				<span class="demo-position"></span>
			</div>
			<div class="visually-hidden" aria-live="polite"></div>`;

		this.frame = $('.demo-frame', container);
		this.stage = $('.demo-stage', container);
		this.position = $('.demo-position', container);
		this.live = $('[aria-live]', container);
		this.playButton = $('[data-demo=play]', container);
		this.initiallyOn = [...$$('.on', this.stage)];

		this.playButton.addEventListener('click', () => this.playing ? this.pause() : this.play());
		$('[data-demo=back]', container).addEventListener('click', () => this.goTo(this.stepIndex() - 1));
		$('[data-demo=next]', container).addEventListener('click', () => this.goTo(this.stepIndex() + 1));

		// the drawing has a fixed size, and is scaled to the space available
		this.resizer = new ResizeObserver(() => {
			this.stage.style.transform = `scale(${this.frame.clientWidth / this.stage.offsetWidth})`;
		});
		this.resizer.observe(this.frame);

		this.render();
	}

	stepIndex() {
		return this.beats[this.beatIndex()].stepIndex;
	}

	beatIndex() {
		const index = this.beats.findIndex(beat => this.time < beat.end);
		return index < 0 ? this.beats.length - 1 : index;
	}

	play() {
		if (this.time >= this.length) this.time = 0;
		this.playing = true;
		this.playButton.innerText = 'Pause';
		let last = performance.now();
		const tick = now => {
			if (!this.playing) return;
			this.time = Math.min(this.time + now - last, this.length);
			last = now;
			this.render();
			if (this.time >= this.length) {
				this.pause();
			} else {
				requestAnimationFrame(tick);
			}
		};
		requestAnimationFrame(tick);
	}

	pause() {
		this.playing = false;
		this.playButton.innerText = this.time >= this.length ? 'Play again' : this.time ? 'Continue' : 'Play';
	}

	// someone stepping through by hand sees the finished step, not the start of it
	goTo(index) {
		index = Math.max(0, Math.min(index, this.demo.steps.length - 1));
		this.time = this.beats.findLast(beat => beat.stepIndex === index).end - 1;
		this.pause();
		this.render();
		this.live.innerText = this.describe(this.demo.steps[index]);
	}

	describe(step) {
		const part = step.part || this.demo.part;
		return `${part ? part + ', step' : 'Step'} ${step.n}. ${step.caption}`;
	}

	destroy() {
		this.playing = false;
		this.resizer.disconnect();
	}

	el(name) {
		return $(`[data-el=${name}]`, this.stage);
	}

	// the middle of an element, in the drawing's own coordinates
	middleOf(name) {
		const scale = this.stage.getBoundingClientRect().width / this.stage.offsetWidth || 1;
		const stage = this.stage.getBoundingClientRect();
		const rect = this.el(name).getBoundingClientRect();
		return {
			x: (rect.left - stage.left + Math.min(rect.width / 2, 120 * scale)) / scale,
			y: (rect.top - stage.top + rect.height / 2) / scale
		};
	}

	showScreen(name, scroll) {
		$$('.demo-screen', this.stage).forEach(el => el.classList.toggle('d-block', el.dataset.screen === name));
		const scroller = $(`[data-screen=${name}] .demo-scroll`, this.stage);
		if (scroller) scroller.style.transform = `translateY(${-scroll}px)`;
	}

	turnOn(name) {
		const el = this.el(name);
		if (el.dataset.group) {
			$$(`[data-group=${el.dataset.group}]`, this.stage).forEach(other => other.classList.remove('on'));
		}
		el.classList.add('on');
	}

	render() {
		const { moveStart, moveEnd, click, typeLength } = ArchiveDemo;
		const index = this.beatIndex();
		const beat = this.beats[index];
		const now = this.time - beat.start;

		// a value that goes smoothly from 0 to 1 between two times
		const progress = (from, to) => {
			const x = Math.max(0, Math.min((now - from) / (to - from), 1));
			return this.reducedMotion ? Math.round(x) : x * x * (3 - 2 * x);
		};
		const clicked = beat.target && now >= click;

		// replay everything that was clicked before now
		$$('.on', this.stage).forEach(el => el.classList.remove('on'));
		this.initiallyOn.forEach(el => el.classList.add('on'));
		let address = '';
		this.beats.slice(0, index + 1).forEach((b, i) => {
			const done = i < index || clicked;
			address = b.address ?? address;
			if (done) {
				b.on?.forEach(name => this.turnOn(name));
				b.off?.forEach(name => this.el(name).classList.remove('on'));
			}
			if (b.type && done) {
				const typed = i < index ? 1 : Math.min((now - click) / typeLength, 1);
				address = b.type.slice(0, Math.ceil(b.type.length * typed));
			}
		});
		this.el('address').innerText = address;

		// the pointer waits where the last click was, then goes to this beat's target;
		// its start is measured on the screen where that click happened
		const previous = this.beats.slice(0, index).findLast(b => b.target);
		let from = { x: 480, y: 330 };
		if (previous) {
			this.showScreen(previous.screen, previous.scroll || 0);
			from = this.middleOf(previous.target);
		}

		// scrolling happens before the pointer sets off
		const scrollTo = beat.scroll || 0;
		const before = this.beats[index - 1];
		const scrollFrom = before?.screen === beat.screen ? before.scroll || 0 : 0;
		this.showScreen(beat.screen, scrollTo);
		const to = beat.target ? this.middleOf(beat.target) : from;
		this.showScreen(beat.screen, scrollFrom + (scrollTo - scrollFrom) * progress(0, moveStart));

		const moved = progress(moveStart, moveEnd);
		const x = from.x + (to.x - from.x) * moved;
		const y = from.y + (to.y - from.y) * moved;
		$('.demo-pointer', this.stage).style.transform = `translate(${x}px, ${y}px)`;

		const ripple = clicked ? Math.min((now - click) / 600, 1) : 1;
		const rippleEl = $('.demo-ripple', this.stage);
		rippleEl.style.opacity = (1 - ripple) * 0.7;
		rippleEl.style.transform = `translate(${to.x}px, ${to.y}px) scale(${this.reducedMotion ? 1 : 0.3 + ripple})`;

		$$('.demo-target', this.stage).forEach(el => el.classList.remove('demo-target'));
		if (beat.target && now >= moveStart) this.el(beat.target).classList.add('demo-target');

		$('.demo-number', this.stage).innerText = beat.step.n;
		$('.demo-caption-text', this.stage).innerText = beat.step.caption;
		this.position.innerText = `${beat.step.part || this.demo.part || 'Ask for your copy'}: step ${beat.step.n}`;
	}
}
