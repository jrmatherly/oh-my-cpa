# Provider terms

Every account and API key in CPA comes with its provider's terms. They say who may use it, and some
of them name proxies. Check them before other people send requests through your install.

**For a group of people, use API keys from an organization's account.** An account sign-in is usually
for the one person who owns it.

This page is not legal advice. It names the rules to check, in our words, as they were on
2027-01-02. Terms change, and a contract of your own can say something else. The provider's page
counts, not this one. Oh My CPA does not check your accounts against any terms, and does not warn you.

## Account sign-ins

You connect these accounts in **OAuth Management**. The table covers the sign-ins whose terms we read.
For Kimi International, Devin, Meta Muse, GitHub Copilot, Google AI Ultra and the sign-ins that
plugins add, use the [questions below](#any-other-provider).

| Sign-in | Rules to check |
| --- | --- |
| Anthropic, with Free, Pro, Max or Ultra | You may not share the account or make it available to anyone else ([consumer terms](https://www.anthropic.com/legal/consumer-terms), section 2). Third-party developers may not route requests through these plans for their users. The sign-in is meant for ordinary use of Claude Code and Anthropic's other apps, and developers may not collect, store or pass on Claude.ai credentials. The usage limits of Pro, Max and Ultra assume ordinary use by one person ([Claude Code legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)) |
| Anthropic, with Team or Enterprise | The [commercial terms](https://www.anthropic.com/legal/commercial-terms) apply. As with the personal plans, the sign-in is meant for ordinary use of Claude Code and Anthropic's other apps, and developers may not collect, store or pass on Claude.ai credentials ([Claude Code legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)) |
| Codex, with a personal ChatGPT plan | You may not share the account or make it available to anyone else, and you may not get around rate limits ([terms of use](https://openai.com/policies/terms-of-use/)) |
| Codex, with ChatGPT Business or Enterprise | Each login is for one person. You may not resell access or get around usage limits ([services agreement](https://openai.com/policies/services-agreement/), sections 3.1 to 3.3) |
| Codex, if you add a **ChatGPT sign-in binding (SIWC)** | These rules come on top of the ones for your plan. An app may not use one person's plan for somebody else's requests, pool plans, or offer a plan as a general API for other tools. It may store the sign-in only locally and under that person's control, and not in a remote or managed environment ([Sign in with ChatGPT terms](https://openai.com/policies/sign-in-with-chatgpt-terms/), sections 1 and 3.1) |
| Antigravity | You may not use its credentials, such as OAuth tokens, in third-party software outside the official Antigravity runtime. Several people may not share or pool one account's allowance. Google can suspend access to Antigravity ([Antigravity terms](https://antigravity.google/terms)). With access through Google Cloud or Gemini for business, the terms that your administrator accepted apply |
| Kimi | A Kimi Code subscription is for personal, interactive use. Sharing an account with others through a reverse proxy breaks the rules. You may not disguise which client sends the requests ([Kimi Code guidelines](https://www.kimi.com/code/docs/en/kimi-code/community-guidelines.html)) |
| xAI | You may not share the account or make it available to anyone else ([consumer terms](https://x.ai/legal/terms-of-service), section 2) |

**Some of these rules concern you even if nobody else uses your install.** CPA is third-party
software. Read the Anthropic, Antigravity and Sign in with ChatGPT terms before you connect your own
account. Anthropic's consumer terms (section 3) rule out automated access without an API key, unless
Anthropic permits it. The Kimi guidelines rule out scripted batch runs.

## API keys

You enter these keys in **API Connections**. Each provider has separate terms for them.

| Provider | Rules to check |
| --- | --- |
| Anthropic | Your own authorized users may use your API key. The usage must be billed to the owner of the key, and you may not resell it or act as an intermediary for it ([Claude Code legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)). You may not resell the service without Anthropic's approval ([commercial terms](https://www.anthropic.com/legal/commercial-terms), section D.4) |
| OpenAI | Your employees and other people whom you authorize can be end users, and you answer for what they do. You may not resell access, and you may not buy, sell or transfer API keys ([services agreement](https://openai.com/policies/services-agreement/), sections 3 and 17) |
| Google Gemini API | It is for professional or business use, and not for people under 18. If you serve people in the European Economic Area, Switzerland or the United Kingdom, you may use only the paid service. Outside these places, Google may use the prompts and answers of unpaid use to improve its products, and people may read them ([Gemini API terms](https://aistudio.google.com/docs/terms)) |
| Kimi platform | You may not share the account's credentials, or let others use the account without authorization. You may offer your own application, built on the API, to other people. You may not sell or transfer API keys. You answer for everything that is done under the account ([platform terms](https://platform.kimi.ai/docs/agreement/modeluse)) |
| xAI | Employees, agents and contractors may use it for your company, and you answer for them ([enterprise terms](https://x.ai/legal/terms-of-service-enterprise)) |

## Any other provider

Look for the answers to these questions in the terms of the account or the key:

- May people other than the owner use it? Do employees count, and do contractors?
- May requests go through a proxy or a third-party tool?
- Does the plan assume use by one person, or interactive use only?
- May the provider keep the prompts or train on them?

## Check your install

1. List what is connected, in **OAuth Management** and in **API Connections**. Write down who owns
   each account and which plan it has.
2. Find out who uses each account. **Request Records** shows the credential and the client key of
   each request. With [company sign-in](company-sign-in.md), Admins and Auditors see the owner of a
   key in **Key Management**. For a request through the [Claude apps gateway](claude-apps-gateway.md),
   they see the person in **Request Records** once that person is linked.
3. For each account sign-in that serves somebody other than its owner, read its terms. If they do not
   allow it, disable the credential and connect an API key for the same models.

CPA chooses an account by the model and your routing settings, and not by the person who asks. If you connect
your own account to an install that others use, their requests can go through it. The Claude apps
gateway does not change that. It tells you who sent a request, and the account that serves it still
has its own terms.

## Keep it current

Read the terms again when a provider announces a change, when you connect a new kind of account, and
when more people start to use the install. If a rule is unclear for your case, ask the provider.
