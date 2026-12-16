# Security policy

## Supported versions

Tokenhaus is pre-alpha. Only the latest commit on `main` is supported.

## Reporting a vulnerability

Please do not open a public issue for security problems.

Use GitHub's private vulnerability reporting: open the repository, go to the Security tab, and choose "Report a vulnerability".

Include a description, steps to reproduce, and the impact. We aim to acknowledge reports within 3 working days and to share a fix plan within 14 days.

## Scope notes

Tokenhaus handles usage metadata (token counts, model names, customer IDs). It is designed not to store prompts or completions. Any path that stores or logs them is a security bug.
