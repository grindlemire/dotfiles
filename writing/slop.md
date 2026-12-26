# Slop patterns

Every pattern here was flagged by Joel in a real draft. The slop check holds
every paragraph against every entry. The `slop` skill owns this file: it
adds and updates entries, in this shape, in the section each one fits.

An entry is a bullet: the pattern in bold, then the rule. Indented fields
under it are optional:

- `flagged:` a line Joel flagged (repeatable). It is exactly as written when
  its draft is public, and otherwise a made-up line with the same pattern.
- `rewrite:` the rewrite he accepted, under the same rule. Pairs with the
  `flagged:` line above it.
- `lint:` the id of the `lint.toml` rule that catches it mechanically.

The evals turn each `flagged:` line into a case the check must catch, and
each `rewrite:` line into a case it must leave alone, so keep both exact.

## Words

- **Promotional adjectives**: powerful, seamless, robust, vibrant,
  game-changing. Joel may use them in his own sign-offs; drafts don't.
  lint: promotional
- **"real"** as a descriptor, in any form. Same family as "truly", "simply",
  "genuinely".
  flagged: "guards against a real risk"
  rewrite: "guards against a risk"
  flagged: "the real card"
  lint: intensifier
- **"whole"**. Cut it, and rewrite the sentence around the specific thing.
  flagged: "shows the whole problem in one place"
  flagged: "ban the whole tool"
  flagged: "Moving one branch's catalog means moving the whole library and copying that catalog out"
  rewrite: "To move one branch's catalog, you export the library's records to a new server and copy that branch's records out"
- **"in one place"**, **"everything after it"**. Vague totalizers that point
  at nothing. Name the place or the thing.
  lint: totalizer
- **A vague share of a whole** ("much of the infrastructure", "most of
  the code"). Name the parts, which is also how the reader checks it.
  flagged: "much of the catalog is outside the app and edited by hand"
  rewrite: "The shelf labels, opening hours and event listings are also outside the app, so their history isn't recorded."
- **"open"** for unresolved questions. Name the concrete limitation instead
  (see "Sections that argue against the idea").
  flagged: "What's still open"
  flagged: "The notes don't say, so it's an open question for the librarians"
  rewrite: "The notes don't say, so I'll ask the librarians"
- **"holds" / "can hold"** for an argument or decision. Say what the reader
  should expect.
  flagged: "why I think that can hold"
- **"settle"** in any form, for what evidence or a check would decide. Say what it would show.
  flagged: "This settles which branch opens first."
  flagged: "These settle which branch opens first."
  rewrite: "Visitor counts for each branch would show which one needs longer hours first."
  flagged: "The floor plan may settle all of this."
  rewrite: "The notes don't show where the new shelves go, and the floor plan may say something different, which makes it the first thing to read."
  lint: settle
- **"never" / "always"** as rhetoric. Keep them only when literally true of
  a fact ("the reviewers never saw that reasoning").
  flagged: "Zero risk was never on offer"
  rewrite: "No setup removes the risk entirely."
- **"still matters"**, **"The X matters"**. Say what the thing does and why.
  flagged: "The visual layer still matters"
  flagged: "Each pull request in a GitHub stack gets a branch of its own, and that matters once a reviewer asks for a change low in the stack."
  lint: still-matters
- **Vague verdicts** like "weren't good enough", and their positive twins:
  "sound", "works" or "is working", "in good shape", "good patterns". Say
  what the thing does or fails to deliver; a heading over good things says
  what to do with them ("What to keep").
  flagged: "I realized multi-thousand-line PRs weren't good enough."
  rewrite: "I realized multi-thousand-line PRs weren't leading to sustainable, reliable software."
  flagged: "The catalog is built on sound patterns"
  flagged: "the catalog code follows good patterns in several places, listed under What is working"
  rewrite: "Each branch keeps its own shelf list, and every list uses the same format."
  flagged: "Each branch's shelf list is separate and much of the catalog is sound"
  flagged: "Several shelves are in good shape"
  rewrite: "Keep these as the library grows"
  flagged: "Lending was slow until spring and mostly steady since."
  rewrite: "From January to March the library lent about half as many books as in later months, and lending has been mostly steady since."
- **Overclaiming superlatives.**
  flagged: "the most trusted machine an organization owns"
  rewrite: "one of the most trusted machines"
- **Vague durations.** Use the actual span when you know it.
  flagged: "for years"
  rewrite: "for a while"
- **Idioms standing in for an argument.** State the mechanism.
  flagged: "That leverage cuts both ways"
  rewrite: "it multiplies a bad change as easily as a good one."
- **"cost" as drama** ("starts to cost something", "shows what that costs")
  when nothing is being priced. Say what starts to behave differently.
  flagged: "It starts to cost something"
- **Physical idioms for how software parts relate** ("hang off", "sit on
  top of"). Say what the relationship is.
  flagged: "and its diff, threads, approvals, and merge button all hang off that pair of branches"
  flagged: "The delays are in the shared shelves under every branch"
  rewrite: "Most of the delays are in what every branch shares, such as the book van and the returns desk"
  flagged: "A few shared vans carry every branch."
  rewrite: "Every branch depends on a few shared vans."
- **"part" / "parts"** to refer to the argument's own structure.
  flagged: "I'm building GitStack for this part"
  rewrite: "to address this"
  flagged: "it has three parts"
  rewrite: "it needs three things"
- **"shape"** as a stand-in noun for a structure or arrangement just
  described ("That shape is a stack"). Name the thing directly.
  flagged: "That shape is a stack, which splits a feature into small reviews that build on each other and land in order, bottom first."
  rewrite: "That's a stack, which splits a feature into small reviews that build on each other and land in order, bottom first."
- **"enterprise"** repeated. Say "organization".
- **Incidental brand names** (Drive) when any equivalent would do. Write
  "internal docs" so the brand doesn't become the focus.
- **Unneeded dates** on things you cite. Cite the thing; drop the date.
  flagged: "which TypeSafe announced in October 2026"
- **Relative dates** ("this week", "recently"). Posts are read long after
  they're written, so give the month and year.
  lint: relative-date
- **Dates and provenance written like a log header**: a day-first date
  ("4 March 2025"), an ISO date in a sentence ("from 2025-01-06 to
  2025-03-04"), or the file and commits a claim came from ("at the commits
  pinned in the pins file"). Nobody talks that way. Write the date the way
  you'd say it ("as it stood on March 4", "between January and early
  March"), and leave commit lists to the file or table that holds
  them.
  flagged: "I counted every shelf on 4 March 2025, without access to the storeroom."
  flagged: "There were 30 book sales from 2025-01-06 to 2025-03-04."
  rewrite: "The library held 30 book sales between January and early March 2025."
  lint: formal-date
- **"X for me"** as a hedge ("isn't a replacement for me"). State the
  claim and its reason, and let the first person elsewhere in the post
  carry whose view it is.
  flagged: "Dia isn't a replacement for me, with AI integrations I can't turn off."
  rewrite: "Dia isn't a suitable replacement, with AI integrations you can't turn off."
  lint: for-me
- **"Happy to X"** as a courtesy offer or concession ("Happy to keep
  X", "Happy to pair on it"). Fold the point into the ask itself, or cut it.
  flagged: "Happy to keep `.agents/skills/`."
  lint: happy-to
- **"choke points"** for shared limits in a system. Say "bottlenecks for
  growth or reliability".
  flagged: "Choke points: shared vans that limit lending, or that one breakdown would stop for every branch."
- **Announcing how a list is processed** ("ranked", "prioritized",
  "categorized") when the reader doesn't need the method. Name the thing
  and what it gives them.
  flagged: "A ranked risk list and a suggested order of work."

## Constructions

- **Colons as emphasis separators.** A colon may introduce a list ("comes
  down to two things: X, and Y"). Nowhere else, including a colon that sets
  up a restatement of the noun before it.
  flagged: "The shape is the same either way: root inside, and a gated network."
  rewrite: "Either way the agent gets root inside the machine and a gated network around it."
  flagged: "What helped most was having the agent build each feature as a stack: a few small reviews in order, each doing one thing."
  rewrite: "I have the agent build each feature as a stack of small reviews that go in order and each do one thing."
  flagged: "Vans: what they carried over time and how much the branches depend on them."
  flagged: "and in how the returns desk is run: by hand, from paper slips, by volunteers."
  rewrite: "and in how the returns desk is run, which is by hand, from paper slips, by volunteers."
  flagged: "once per branch: a dozen copies of each overdue notice"
  A bold run-in lead ends with a period, not a colon, and the sentence after it stands on its own.
  flagged: "The catalog is one web app, set up once per branch: 12 copies in use."
  rewrite: "The catalog is one web app, and the library runs 12 copies of it, one per branch."
  flagged: "**Lost books: one wrong label can hide a book from every branch.**"
  rewrite: "**Lost books.** One wrong label can hide a book from every branch."
  flagged: "**Visits and lending:** visitors, loans and returns at each branch, and van trips."
  rewrite: "**Visits and lending.** Counts of visitors, loans and returns at each branch would show which one needs another van first."
  rewrite: "once per branch, which is a dozen copies of each overdue notice"
  flagged: "exist only because of a typo: the label printer reads"
  rewrite: "exist only because of a typo, since the label printer reads"
- **"What changes is X" / "What's left is X" / "What they're missing is X".**
  Pseudo-cleft reveals. Fold into the sentence before or state X directly.
  rewrite: "They just haven't put those pieces together this way yet."
  lint: pseudo-cleft
- **"Doing X means doing Y" for what a product makes you do.** It turns a
  step into an equation. Say who does what ("you search your tabs by typing
  %"). Defining a term this way is fine ("Stacking means splitting a change
  into…"), so there's no lint rule.
  flagged: "searching your tabs means typing % in the address bar"
  rewrite: "you search your tabs by typing % in the address bar"
- **"Both did X."** Say who built what and what it shows.
  flagged: "Both drew the line at the network."
  rewrite: "Model providers have already built similar controls into their own agents, which says something about the approach."
- **"X is Y that nobody can Z."** Say the concrete limit.
  flagged: "a denylist nobody can audit"
  rewrite: "a denylist covers only the tools someone thought to list."
- **Abstract subjects deciding abstract quantities.** These sound
  meaningful and say nothing. Say what happens.
  flagged: "The box and its delegated identity make that context reachable"
  flagged: "the systems around it decide how much of it reaches the work."
  rewrite: "An agent gives an engineer a lot of leverage, and most organizations waste much of it."
  flagged: "One breakdown or one busy branch reaches every reader, and growth reaches the vans and the returns desk first."
  rewrite: "If the big van breaks down, the 9 branches on its route get no deliveries, and if the small one does, 3 don't."
  flagged: "Whether they still open needs a check at the branch"
  rewrite: "Someone at the branch needs to check whether they still open"
  flagged: "Order on the shelves rests on labels that only some volunteers re-check, a shared stamp, and one paper list"
  rewrite: "On the shelves, the order of books depends on labels that only some volunteers re-check."
- **"X follows from Y"** for an idea or rule. It announces a justification
  instead of giving one, and the justification usually isn't needed. Cut it
  and say something the reader can use.
  flagged: "The rule follows from how a stack lands."
  flagged: "and most of the trouble with GitHub's stacks comes from that choice."
  rewrite: "Those approvals don't all fall on one person, though, since each review in the stack can go to a different reviewer."
  lint: follows-from
- **"Now X do Y"** as a dramatic turn. Write the claim at normal speed with a
  connective.
- **"the part X"**. Name the things.
  flagged: "the part nobody wrote down"
  rewrite: "things that aren't written down anywhere, like why the architecture looks the way it does…"
- **"not X, the goal is Y"** and every other "not X but Y" reveal. State Y.
- **"No X, Y" openers** and paired verdicts. State the positive thing
  plainly.
  flagged: "Code shifted. Pull requests didn't."
- **"The hard part is…"**, **"X can't Y that"**. Say who does what,
  concretely.
  flagged: "A human can't review that"
  lint: hard-part
- **Throat-clearing.** A sentence that only announces the next sentence gets
  deleted.
  flagged: "Here's the thing"
  flagged: "There's a simple test for this."
  lint: throat-clearing
  flagged: "The hotfix box and the bypass note go together."
  flagged: "Steps 7 and 8 together show two problems."
- **Honesty announcements.** State the limitation; the reader sees the
  honesty.
  flagged: "I don't want to oversell this"
- **Fragment answers.** Answer a question with a full sentence.
  flagged: "Why is the laptop such a bad place? Because of what the engineer can do from it."
  rewrite: "An engineer's laptop is one of the most trusted machines an organization owns, since a person with judgment sits in front of it."
  The same goes for opening an answer with a bare verdict ("No.", "Yes.", "It can."): fold it into the sentence that follows.
  flagged: "Actual visits, late returns, whether the shelves match the catalog, and whether the spare keys work."
  rewrite: "The catalog can't show actual visits or late returns, whether the shelves match it, or whether the spare keys work, and each needs someone at the branch to check."
  flagged: "Only partly. 8 of its 12 branches have the new labels"
  rewrite: "Only partly, since 8 of its 12 branches have the new labels"
  flagged: "Not today. Opening hours are split across three notice boards"
  rewrite: "Not easily, because opening hours are split across three notice boards"
- **Verbless fragments** standing as sentences ("Cheapest first.", "Four steps, then the ask."). Every sentence needs a subject and a verb, unless the structure requires a label, such as a title, heading, table cell or bold lead.
  flagged: "Four steps, cheapest first. None needs a decision about the new building."
  rewrite: "The four steps below start with the cheapest, and none of them waits on a decision about the new building."
  flagged: "Cheapest first. None depends on a decision about the new building."
  Telegraphic report openers are the same pattern: a noun phrase with no subject, then a colon and more fragments. Give the sentence a subject and a verb, and say who did what.
  flagged: "Shelf count of the library as of 2025-03-04: every branch visited once, no access to the storeroom."
- **Symmetrical, lyrical sentences** that repeat a noun for rhythm.
  flagged: "the tool is the only place to draw the line, so the line lands on the tool, and the harmless uses get banned along with the dangerous ones"
  rewrite: "The laptop gives a security team no other place to enforce a rule, so they ban the tool outright, harmless uses included."
  flagged: "The volunteers built most of the catalog, and the catalog depends on them."
  rewrite: "The volunteers built most of the catalog, and the library still depends on them for new labels."
  flagged: "a key shared by every branch opens every branch if it's lost"
  rewrite: "a lost shared key opens every branch"
- **Naming sentences.** Introduce the term in use.
  flagged: "I'll call that machine the box."
  rewrite: "Give the agent its own box."
  lint: naming
- **Unanchored references.** Every pronoun has one clear referent; when "it"
  could mean two nouns, name the one you mean.
  flagged: "The reverse also holds"
  flagged: "and organizations handle it differently"
  flagged: "Each new branch adds to that load, and several limits are reached by summer."
  rewrite: "Each new branch adds van trips, and by summer the two vans run out of hours in the day."
  flagged: "Books leaving through returns boxes and visiting schools, each of which needs a lending form"
  rewrite: "The red lines carry books and the dashed ones may, and each school that receives them needs a lending form"
  flagged: "The visiting school, top left, is a borrower that volunteers hand boxes to, and the labels name an old address"
  rewrite: "The visiting school, top left, is a borrower. Volunteers hand it boxes, and the labels on those boxes name an old address"
- **Odd metaphors.**
  flagged: "code was how that thinking reached the machine"
  rewrite: "Engineering has always been about thinking clearly and communicating intent, and for most of its history that intent was written in code."
- **Backwards framing** describes what should happen as if it already does.
  flagged: "those fundamentals are where an engineer's time goes"
  rewrite: "an engineer should spend more time on those fundamentals and less on the mechanics of the code itself."
- **"X only happens when Y"** as a conditional verdict that sets up the
  product as the answer. State the aim and what was done about it.
  flagged: "We want golfers to keep using the method, and that only happens when tracking takes almost no effort."
- **A "since" or "because" clause that explains nothing in its sentence.**
  The reason has to answer why the main clause is true. When it supports a
  different point, give that point its own sentence.
  flagged: "built for teams whose coding agents write most of their code, since a multi-thousand-line pull request is too big for anyone to review carefully"
  rewrite: "GitStack (gitstack.sh) is a Git host and code review tool for teams whose coding agents write most of their code."
- **Awkward appositives.**
  flagged: "Unit and integration tests are a start, and one we've relied on"
  rewrite: "are a good start, and engineers have relied on them for a long time."
- **Comparatives with no comparison** ("weaker controls", "less protected").
  Say what the thing is or where it goes.
  flagged: "Rare books and maps sit in rooms with weaker locks."
  rewrite: "Rare books are on the open shelves, and maps are kept in the staff kitchen."
- **Vague verbs that have to be decoded** ("has lasted"). Say what is
  measurably true.
  flagged: "and more of the 2019 labels have lasted"
  rewrite: "and more of the labels printed in 2019 are still on the shelves"
- **Compressed adjectives** that land on the wrong noun ("the cheapest
  copies" when the fix is cheap, not the copies). Spell out the relation.
  flagged: "Stop the cheapest copies"
  rewrite: "Stop the copies that are easiest to stop"
- **An assertion right after a disclaimer.** If the sentence before says it
  can't be known, don't state it as fact; hedge it in the same sentence.
  flagged: "The catalog can't measure it. Most of the time goes into sorting returns"
  rewrite: "Loan dates don't show when a book was shelved, so the catalog can't measure it, though sorting returns is the likely bulk of the time"

## Rhythm

- **Alliteration** in titles and thesis lines. Name the subject plainly,
  in the words a reader would search for.
  flagged: "A pile of pull requests"
  rewrite: "GitStack vs. GitHub stacked pull requests"
- **Short dramatic sentences**, alone or in stutter runs. Merge them into a
  sentence that carries its reason.
  flagged: "The order matters."
  flagged: "Fix the environment and the agent gets fast. Then the code arrives in volume."
  flagged: "So we built one together."
  rewrite: "My brother [name] is a student in the Scoring Method community, and he and I built TSM Caddie (tsmcaddie.com) because he wanted a faster way to keep his Scorecard and Practice Card than filling them in by hand."
  flagged: "It rests on a few volunteers."
  rewrite: "A book sale is a day of carrying boxes, and three volunteers ran almost every one."
  flagged: "It is the cheapest fix on the list."
  rewrite: "Print each branch's overdue notices once instead of once per desk, which is a small change to how the printer is set up."
  flagged: "The catalog measures loans. Reading groups, talks, repairs and work in the storeroom don't show in it."
  rewrite: "The catalog counts only loans, so reading groups, talks, repairs and work in the storeroom don't show in these numbers."
- **One-line product closers** like "X is built around that." or "Y is
  built for that." A short declarative that lands the product as the
  answer reads as an ad. End on the idea, and when the product comes up,
  say in a full sentence what it was built on and why.
  flagged: "GitStack is built around that."
  lint: built-around-that
- **Juxtaposed pivots** read as drama. Open with "However," or "That said,"
  so the turn is conversational.
  flagged: "Engineering is still here."
- **Over-dramatic endings to a contrast.** Join the two halves with "but".
- **Dramatic time claims.** Make the comparison without the flourish.
  flagged: "a decision they made ten years ago"
  rewrite: "the same kind of decision."
- **Rule-of-three padding.** Three items only when there are three things.
  flagged: "that order cannot be checked, copied or rebuilt from the catalog"
  rewrite: "that order exists only on the shelves, so it can't be rebuilt from the catalog"
- **Repeated phrases.** No phrase more than twice in a post; past that it
  reads as a tic.
  flagged: "The catalog can't answer that."
  rewrite: "Loans per branch are in the desk diary, which is kept for a year"
- **Em dashes**, anywhere a person reads. Use a period, comma, or
  parentheses.
  lint: em-dash

## Structure

- **Signposts and caveats before the point.** A label ("Bottom line:"), a
  pointer to another page ("(Practices page)", "The Roadmap orders these"),
  or a line about how the content is organized, ahead of what the reader
  came for. Lead with the point; the detail and pointers come after it. A
  summary leads with the state of things, the good with the bad, rather
  than a list of faults. Name a section in a link or in plain words, not as
  a capitalized title mid-sentence.
  flagged: "Bottom line: each branch keeps its own shelf list, and the What to keep section lists the habits worth building on."
  rewrite: "Each branch keeps its own shelf list, and every list uses the same format. Most of the delays are in what the branches share and in how books are returned."
  flagged: "Each finding names the practice it falls short of (Practices page). The main gaps are:"
  rewrite: "These are the biggest gaps against common practice."
  flagged: "The Roadmap orders these. The first are counts at the returns desk, then small changes:"
  rewrite: "Start with counts at the returns desk, then make small changes."
- **A category label leading each list item** ("For infrastructure as code
  and safe change (framework, pillar), X, Y and Z are…"). The reader gets a
  taxonomy before anything happens. Lead with what is wrong and what it
  causes, then name the practice or framework at the end.
  flagged: "For cataloging and safe storage (Library Handbook, Shelving), the shelf labels, opening hours, spare keys and event listings are outside the catalog, and changes are made on paper with no second look"
  rewrite: "Label changes go straight from a paper slip to the shelf. The shelf labels, opening hours, spare keys and event listings aren't in the catalog, so their history isn't recorded, and nobody checks a label before it's printed (Library Handbook)."
- **A sentence that only lists things, with a count nobody needs** ("comes
  from about 9 lists: A, B, C, D…"). Say what the list means for the
  reader instead, and leave the inventory to the page that holds it.
  flagged: "The yearly count comes from about 9 lists: branch diaries, loan slips, older card files, van logs, sale receipts, and school forms"
  rewrite: "The yearly count comes from several lists that record the same loans, and they're kept in step by hand, so some disagree."
- **A vague verdict** ("in good shape", "in reasonable shape", "solid").
  Say what is good about it.
  flagged: "The card files, the van logs and the front desk are in good shape."
  rewrite: "The card files are in order, and the van logs and the front desk record every loan and have a named owner."
- **Clauses that bend the sentence around an abstraction** ("pieces that
  one breakdown would stop for every branch"). Say it in the order it
  happens, with a plain subject.
  flagged: "These are the shared vans that limit lending, or that one breakdown would stop for every branch (Deliveries page)."
  rewrite: "These are what a busy month runs into first. Several have no spare, so one breakdown reaches every branch."
- **Restating what the reader already knows.** In a message, an opening
  that spells out what the writer is obviously doing (what they're
  reviewing, which document they're following) when the context implies it.
  Start with why you're writing.
  flagged: "What I'm counting: the library's shelves and storerooms (all branches, card files, van logs and returns boxes), following the checklist."
  A review comment saying the writer reviewed the PR is the same thing.
  flagged: "Thanks for the PR! I reviewed it and here are some thoughts."
  rewrite: "Thanks for the PR!"
  lint: restate-opener
  The same goes for an intro that explains where content came from, its
  caveats, or how to use the page, when the reader can tell.
  flagged: "Drawn from the card files and van logs. They show what was written down, which may not match what is on the shelves. Click any map to zoom in."
  flagged: "These are the listed hours, and what a branch actually keeps can lag behind them"
  flagged: "so the map shows the planned route and this count could not check the actual one"
  rewrite: "Which books each branch has out is visible only at the desk, not in the catalog."
  A summary's opening that tours the other pages ("The Architecture page
  describes…, Findings holds…") is the same filler: the menu already says
  where things are. A scope disclaimer at the top goes too: even a one-line
  "I only looked at the code" was cut. The fix is to delete these, not to
  reword them.
  flagged: "The Branches page describes the library as it is. The checklist gives an answer for every shelf. Deliveries covers shared vans and busy months. Notes holds the counts, options and longer questions for each branch."
  A scope note written as a label and passive report ("Scope. This review covers…") reads as a form. When the caveat is needed, say it directly, and tell the reader what to do about it.
  flagged: "Scope. This count covers the shelves only: every branch as of 4 March 2025. It had no access to the storeroom, so each point describes what the labels say. The storeroom may differ."
  rewrite: "Everything here comes from the shelves as they stood on March 4, not from the storeroom. Where the storeroom differs from the shelves, the storeroom is right, so flag any difference you know of."
  A caveat that earns its place in a brief is filler on a cover, landing page or page subtitle, where it has no job. Cut it there, along with subtitles that restate the page title.
  flagged: "A shelves-only count of every branch as of 4 March 2025. Where the storeroom differs from the shelves, the storeroom is right, so flag any difference you know of."
- **"What I'll present"** framing when the message is a preview asking for
  steer. Say what you're looking into so the reader can redirect it.
  flagged: "What I'll present:"
- **Formal organizing phrases** that name a document's structure instead of
  the subject ("By checklist area", "Per section 3"). Name the areas themselves in
  plain words.
  flagged: "By checklist area (shelving, vans and routes, returns, opening hours, keys and alarms): where common library practice isn't being followed, and where things are in good shape."
- **Decorative label lines** above a title: a small product name and date
  (an "eyebrow"), or a date stamp and footer the reader doesn't need. Start
  with the title.
  flagged: "Shelfmark · 4 March 2025"
  A label that categorizes the title under it ("Library count · Notes") is the same pattern, since it reads as a byline.
  flagged: "Library count · First notes"
- **Questions to the reader as bullet points.** Ask them in a sentence or
  two of prose.
  flagged: "- Is there anything you expected that isn't on this list?"
- **Opening on "you" in a scene** without setting it up puts the reader in a
  role they may not hold. Open with "Suppose you are…" so the role is an
  invitation, tell the scene in "you", and keep the closing scene in the
  same person.
  flagged: "You ask the agent to read the design doc…"
  rewrite: "Suppose you are an engineer at an organization with something to protect, and you sit down with a coding agent to build a feature from a design doc."
- **Opening on "the demos"** or another contrast with how things look
  elsewhere. Start in the scene the post is about, and end the opening on
  what the post shows is possible.
  flagged: "The demos show a coding agent with free rein over a fresh project, turning a prompt into a working feature in a few minutes."
  rewrite: "Suppose you are an engineer at an organization with something to protect, and you sit down with a coding agent to build a feature from a design doc."
- **Teaser descriptions** that promise a demonstration ("One small feature,
  followed through both tools, shows…"). Say what the post compares and
  what it covers.
  flagged: "One small feature, followed through both tools, shows what that costs."
- **Wordy titles.** Cut every word the title still works without.
  flagged: "Engineering after hand-written code"
  rewrite: "After hand-written code"
- **"What I ran into" titles** and their kin ("What I learned"). They
  announce that the post holds findings instead of giving one. Put the
  finding itself in the title.
  flagged: "What I ran into building an Arc-style tab switcher as a Chrome extension"
  rewrite: "I made an Arc-style tab switcher for Chrome, and since chrome.commands doesn't tell you when Cmd is released, the overlay listens for it inside the page"
  lint: teaser-title
- **Clean-cut one-line hooks**, in a title or an opening line: a tidy "I
  made X for Y", or a flat news fact ("X shuts down on <date>, and…") put
  first for effect. They read as copy. Start the way a person would say it,
  from their own situation.
  flagged: "I made an Arc-style recent-tab switcher for Firefox and Zen"
  rewrite: "Coming from Arc, I made a Cmd+J recent-tab switcher that works in Firefox and Zen"
  flagged: "Arc shuts down on December 22, and its tab switcher was the main thing keeping me on it."
  rewrite: "I was one of the last few people holding onto Arc even after The Browser Company stopped developing it, because I couldn't give up Cmd+J to jump between my recent tabs."
- **Status text that narrates what a control already says.** In UI copy, a
  line beside a button that restates its state. Let the button carry the
  state, and keep labels short and literal.
  flagged: "Edits since R1684, not published"
  rewrite: "Update review"
- **Announcing what comes next**, in any form: roadmap paragraphs, "I'll
  start with X, since Y", "which I'll come back to below". Start the next
  section; the heading and the first sentence carry the transition.
  flagged: "The boundary comes first. Then the agent's experience."
  lint: announce
- **Referring to the post or design from inside it.** State the consequence
  directly.
  flagged: "nothing in this design works"
  rewrite: "every token the agent reads leaves the organization, which is a much bigger problem than any web request."
  lint: self-reference
- **Sections that argue against the idea.** Name the concrete limitation as
  the heading ("No filter is perfect") and treat each item as a problem to
  work on.
  flagged: "What's still open"
  flagged: "Where this falls short"
- **Invented taxonomies** frame options as a formal system.
  flagged: "a proxy, which sorts each request into a tier"
  rewrite: "There are a few strategies for handling traffic that leaves the box, and an organization will likely mix them."
- **Options split by commentary.** When presenting a choice, put the options
  in adjacent sentences, then comment. When the post proposes its own path,
  name the existing options first and then the third way ("Some restrict
  their agents… Others restrict almost nothing… I think there's a third
  option").
- **Parts before the whole.** Define the system before listing its parts,
  and give each part a bold run-in lead so it stands out.
- **One-word bold label openers** ("**Purpose.**") that tag a paragraph
  like a form field. Run-in leads belong to a list of parts; elsewhere, open
  with the sentence itself.
  flagged: "**Purpose.** TSM Caddie is a companion for The Scoring Method, on the course and in practice."
  flagged: "**What it means.**"
- **Bold for emphasis.** In a long document for a busy reader, bold marks the
  sentences that carry the gist, so reading only the bold gives the point of
  each section. Bold whole sentences, about one per paragraph or item, and
  never a word or phrase for emphasis. Run-in IDs and labels that tell a
  skimmer nothing ("**12. F-1.2-04**") stay plain.
- **Forward references.** A sentence or bold line that leans on a concept
  the post hasn't introduced yet. End on the need and introduce the concept
  where it belongs.
  flagged: "If the guardrail lives at the network…"
  flagged: "None of the hardware is new"
  rewrite: "The guardrail needs to live somewhere the agent can't reach"
- **Citations dropped in as framing.** A quote needs to say plainly what it
  means for the argument.
  flagged: "Donella Meadows called the places… leverage points, and finding them is how I think about this work."
- **Evidence detours that stall the spine.** A section of bolded examples
  (kernel, Gerrit, Phabricator, LLVM) proving a side point "gets off the
  path." Use one paragraph, a clause and a link per example, then back to
  the chain.
- **"How to read this post" boxes.** Joel removed them. Don't add one.
  lint: how-to-read
- **Out-of-audience asides.** Cut what doesn't serve the reader the post is
  for.
  flagged: "For a solo developer it might be a Mac mini in a closet"
- **Generic summary sentences.** Replace with the specific mechanism.
  flagged: "The box puts them in one place where you can watch them."
  flagged: "The book van is high-value and a dependency. The rental terms on repairs, mileage and return are part of the library's risk."
  rewrite: "The library relies on the rented van for most deliveries, so if the rental ends, the branches get only the books they already have."
- **Section wrap-ups that add a new mechanism.** A closing paragraph
  summarizes what the section's pieces achieve together.
  flagged: "Review also covers the write path out of the box…"
  rewrite: "With changes structured, agents taking the first passes, and risk scores routing attention, the firehose becomes manageable."
- **Sentences that trail off** without finishing their thought. Finish them.
- **Weak endings** that gesture at earliness or open problems. End on a
  concrete claim, ideally one that closes a loop the opening started.
- **A call to action Joel didn't ask for.** Propose one; drop it if he isn't
  sold.
- **Every list item built as an "X, Y, and Z" triple.** Read aloud, a list
  where each item has three clauses sounds templated. Keep the one or two
  facts that matter and leave the rest to the detail.
  flagged: "The shelf labels, opening hours and spare keys are outside the catalog, changes are made on paper, and nothing in the catalog says who holds a key."
  rewrite: "The shelf labels and opening hours are outside the catalog, and nothing in the catalog says who holds a key."
- **Templated verdict blocks.** A repeated "what it means" paragraph after
  each section that restates the bullets in the same shape. Give a concrete
  consequence for a person, or cut it.
  flagged: "Nobody can show from the catalog what the shelves look like, a wrong label reaches every branch at once, and finding a book depends on steps that have not been written down."
  rewrite: "A wrong label from one printer can hide a book in every branch, and if the card files are lost, nobody has tried rebuilding them."
- **Answers that don't answer.** When a question has a yes or no answer,
  give it first in the sentence, then the facts.
  flagged: "Can we lend from another town? The catalog lists one town per card,"
  rewrite: "Not from anything in the catalog, which lists one town per card,"
- **A bullet that tacks on an unrelated point.** Give the second point its
  own bullet.
  flagged: "Closing a branch has no procedure for its card files"

## Claims and attribution

- **Opinion verdicts in a findings report** ("a good base to build on",
  "well built", "the cheapest fix", "the easiest copies", "more places than
  it needs to be"). State what is there and what it does, clinically; the
  reader draws the verdict.
  flagged: "Each branch keeps its own shelf list. That's a good base to build on."
  rewrite: "Each branch keeps its own shelf list, and every list uses the same format."
  flagged: "Some of it is well built."
  flagged: "Loan slips are copied to more places than they need to be."
  rewrite: "Loan slips are copied into two other folders."
- **Overclaiming a tool** when the point is that a system checks outbound
  traffic. Describe the category (block, or allow with an audit record),
  then name products as examples among several, including build-your-own.
  flagged: "Classifiers solve this"
- **Strong guarantee sentences.** Describe the mechanism and let the reader
  judge it.
  flagged: "…make it a gate worth trusting"
- **Equating the agent with the engineer.** An engineer stops to think
  before something expensive; an agent may not.
  flagged: "an agent that can't do more damage than the engineer it works for."
- **A document as the one who did the work** ("this review read", "the review
  couldn't see", "the report found"). A review or report doesn't read,
  see or check anything; a person did. Say who did it, usually "I", or state
  the fact about the code ("Running state isn't in the code").
  flagged: "This review read every shelf label on 4 March 2025, without access to the storeroom."
  flagged: "The review couldn't see the storeroom, such as boxes packed by hand"
  rewrite: "The storeroom isn't in the catalog, such as boxes packed by hand"
  flagged: "Catalog reading shows nothing prints the event listings, so they are written and put up by hand"
  rewrite: "Event listings are written and put up by hand, one branch at a time. Nothing in the catalog prints them"
  lint: document-actor
  rewrite: "The goal is to give the agent free rein inside the box without letting anything harmful leave it."
- **False justifications.** Give the actual reason.
  flagged: "it gets root because there's nothing inside worth protecting"
  rewrite: "the agent gets root because the protection sits at the network."
- **An example stated as universal.**
  flagged: "because any URL can carry data and a patient attacker can split it across many requests"
  rewrite: "For example, a patient attacker could split data across many requests that each look harmless."
- **Imprecise measures**, when the point is that the answer can be looked
  up.
  flagged: "could answer the agent's question in a minute"
  rewrite: "If someone on the team could answer the agent's question by looking it up, the agent should be able to look it up too."
- **Rules readers will dispute.** State the aim instead.
  flagged: "Cheap layers should run constantly, and expensive layers should run rarely"
  rewrite: "fast, reliable checks on the business logic that don't depend on the UI."
- **Only the dramatic failure**, when the common failure is mundane. Lead
  with the common case.
  flagged: "If a poisoned README talked the author into something"
  rewrite: "If the author agent talked itself into an overengineered design, or a poisoned README talked it into something worse…"
- **Weak or repeated analogies.** Cut an analogy that doesn't carry the
  argument.
  flagged: "can email the source code to anyone in the world"
- **Points that don't matter**, like logging when everything should be
  logged anyway. Cut it.
  flagged: "with every request that leaves the box on record"
- **Overstated scenes** that imply dumping all context in.
  flagged: "it reads the design doc, the code, the dashboards, and last month's incident review"
  rewrite: "As the engineer describes what they want, the agent pulls in the supporting material it needs."
- **Autonomy framed as abandonment.** Quality problems at that stage point
  to gaps in tooling or skills.
  flagged: "Then the engineer leaves it alone."
  rewrite: "During implementation the agent works with more autonomy, building to the spec it designed with the engineer."
- **Asserting a contested claim for agreement.** Ground it in what Joel has
  observed.
  rewrite: "From the engineers I talk to… it looks like we've already started signing off on code we haven't fully read."
- **Veiled former-employer anecdotes** read as dodging a name readers can
  guess. Make the point as general argument with no first-person story.
  flagged: "At a previous job, at a large company, we stacked changelists"
  rewrite: "each review lands as its own commit and can be reverted without touching the others, so each one gets its own sign-off."
- **Citing the research behind the post** ("in our test", "we saw both"). The
  reader wasn't there, and Joel writes as "I", not a research "we". State
  what the research found as the fact it is. "We" stays fine for walkthrough
  steps the reader follows.
  flagged: "In our test the endpoint's pull request ran CI twice on the same commit"
  rewrite: "Sometimes the endpoint's pull request can run CI twice on the same commit"
  flagged: "We saw both in our test."
- **Inventing events in Joel's life**, including anecdotes, feelings,
  incidents, testimonials, and stats. Write it as a general example, untied
  to him, or leave `[ANECDOTE: what kind]` and ask.
  flagged: "Teams tell me their app can't be verified"
- **Credential waving.** State the reason; the reader doesn't need the
  credential.
  flagged: "I've seen why from the inside"
- **Aggressive generalizations about people.** Cut or soften to Joel's own
  experience.
  flagged: "Most engineers are weaker at one of them than they realize"
- **Stating the default** as if it were a selling point ("free on every
  plan"). Readers assume a feature is free unless told it's paid.
  flagged: "It's free on every plan, and a stack merges in one step."
- **Over-specific mechanics that misstate the idea.**
  flagged: "three agents, three boxes"
  rewrite: "an engineer whose agents need more compute gets more boxes."
