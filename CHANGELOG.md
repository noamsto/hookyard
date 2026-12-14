# Changelog

## [1.4.3](https://github.com/noamsto/hookyard/compare/v1.4.2...v1.4.3) (2026-12-14)


### Bug Fixes

* **priors:** import a quoted date-only top-level modified ([#341](https://github.com/noamsto/hookyard/issues/341)) ([20261d2](https://github.com/noamsto/hookyard/commit/20261d2da91af954c70f89859f11b93cbdec87ef))
* **priors:** keep a top-level modified on import ([#336](https://github.com/noamsto/hookyard/issues/336)) ([ab48753](https://github.com/noamsto/hookyard/commit/ab4875387564dee56b593f19228e983d9fbcbe75))

## [1.4.2](https://github.com/noamsto/hookyard/compare/v1.4.1...v1.4.2) (2026-12-08)


### Bug Fixes

* **priors:** actionable error for a stray .git above the state dir ([#334](https://github.com/noamsto/hookyard/issues/334)) ([e8c282c](https://github.com/noamsto/hookyard/commit/e8c282c1204ce3f3443d8ea42d5adbb5d8f79319))

## [1.4.1](https://github.com/noamsto/hookyard/compare/v1.4.0...v1.4.1) (2026-12-04)


### Bug Fixes

* **priors:** write guard does not judge a dir named in prose as a write target ([#331](https://github.com/noamsto/hookyard/issues/331)) ([3e77011](https://github.com/noamsto/hookyard/commit/3e7701181af89923d577cd66f4bd06d5b784346a))

## [1.4.0](https://github.com/noamsto/hookyard/compare/v1.3.0...v1.4.0) (2026-12-04)


### Features

* add the agy engine and Grok Build hook rendering ([#329](https://github.com/noamsto/hookyard/issues/329)) ([ee09383](https://github.com/noamsto/hookyard/commit/ee0938382ac1c5d8b214339783966da2ecacd97f))

## [1.3.0](https://github.com/noamsto/hookyard/compare/v1.2.0...v1.3.0) (2026-12-03)


### Features

* **priors:** store boundary: a store account owns the checkouts, the guard turns advisory ([#284](https://github.com/noamsto/hookyard/issues/284)) ([#327](https://github.com/noamsto/hookyard/issues/327)) ([acf246e](https://github.com/noamsto/hookyard/commit/acf246ed5c41da8ff78a2f0df00d4cfdd00091e8))

## [1.2.0](https://github.com/noamsto/hookyard/compare/v1.1.1...v1.2.0) (2026-12-01)


### Features

* **priors:** gate classifies forged reads as forge-read ([#323](https://github.com/noamsto/hookyard/issues/323)) ([7d68d1e](https://github.com/noamsto/hookyard/commit/7d68d1e2819119503bdfbed7c220efc3793fa258))

## [1.1.1](https://github.com/noamsto/hookyard/compare/v1.1.0...v1.1.1) (2026-12-01)


### Bug Fixes

* **priors:** write guard denies a find write from a start path it cannot resolve ([#298](https://github.com/noamsto/hookyard/issues/298)) ([#318](https://github.com/noamsto/hookyard/issues/318)) ([6055f1a](https://github.com/noamsto/hookyard/commit/6055f1a8292f4ece4e1a5d84444c7d42e8fa4a1e))

## [1.1.0](https://github.com/noamsto/hookyard/compare/v1.0.0...v1.1.0) (2026-11-30)


### Features

* **envelope:** export engine process names ([#316](https://github.com/noamsto/hookyard/issues/316)) ([56bf915](https://github.com/noamsto/hookyard/commit/56bf915508f2ce796aaf5c9e3121d9db3126f93a))

## 1.0.0 (2026-11-29)


### ⚠ BREAKING CHANGES

* **priors:** remove attestation, make reviewed a plain label ([#290](https://github.com/noamsto/hookyard/issues/290))

### Features

* add a fire-and-forget handler lane ([#37](https://github.com/noamsto/hookyard/issues/37)) ([731b5f0](https://github.com/noamsto/hookyard/commit/731b5f0575e94d7b002a6f9ab13655359be8e3c0))
* add Pi as a fourth engine ([#26](https://github.com/noamsto/hookyard/issues/26)) ([9ffdaa7](https://github.com/noamsto/hookyard/commit/9ffdaa7b2d16237150d28b7a850bc56c5603bc6d))
* consolidate pi's hook surface behind hookyard's bridge ([#71](https://github.com/noamsto/hookyard/issues/71)) ([f7ada54](https://github.com/noamsto/hookyard/commit/f7ada54b672ab1f45761bfebab615a628177e30c))
* emit the Claude Code hooks block for Nix to place ([#38](https://github.com/noamsto/hookyard/issues/38)) ([19afa0d](https://github.com/noamsto/hookyard/commit/19afa0dc86a9ed2f9441f3aeda7830a9c1ecfdcf))
* **envelope:** normalize inbound hook payloads into one envelope ([#14](https://github.com/noamsto/hookyard/issues/14)) ([27c05f9](https://github.com/noamsto/hookyard/commit/27c05f93da8db65f9bb69462a13ba1f1efb5c22b)), closes [#8](https://github.com/noamsto/hookyard/issues/8)
* **envelope:** publish normalized hook envelope as pkg/envelope ([#309](https://github.com/noamsto/hookyard/issues/309)) ([d2e4a82](https://github.com/noamsto/hookyard/commit/d2e4a82c96c1e80a9b34a113527d295e89c07375))
* gate manifests at build time and detect generation drift ([#65](https://github.com/noamsto/hookyard/issues/65)) ([2673bfe](https://github.com/noamsto/hookyard/commit/2673bfe5430024f4361b394b941c2b8e8a6ce1d5))
* hookyard build for Claude Code ([#51](https://github.com/noamsto/hookyard/issues/51)) ([#54](https://github.com/noamsto/hookyard/issues/54)) ([b01dc5f](https://github.com/noamsto/hookyard/commit/b01dc5f51ad17cc91063dc1dd10fb07dc15c451b))
* implement the always-on event record ([#13](https://github.com/noamsto/hookyard/issues/13)) ([18dc444](https://github.com/noamsto/hookyard/commit/18dc444dc008bcef829574c07873a8ebd765a91b))
* install the yard bridge into every configured pi settings dir ([#74](https://github.com/noamsto/hookyard/issues/74)) ([e010d36](https://github.com/noamsto/hookyard/commit/e010d362859b72b68433a44b079b94371589effe)), closes [#73](https://github.com/noamsto/hookyard/issues/73)
* manifest-independent Claude Code overlay with a fixed event catalog ([#60](https://github.com/noamsto/hookyard/issues/60)) ([0557697](https://github.com/noamsto/hookyard/commit/055769735d7c35f7c6239266aa2350b4564a774b))
* **pi:** adopt pi 0.87's turn-end boundary — outcome, settle mapping, bounded continuation ([#79](https://github.com/noamsto/hookyard/issues/79)) ([83aa9cc](https://github.com/noamsto/hookyard/commit/83aa9ccefddaafe08714ce0aa0828135ca939a5f))
* **pi:** deliver standalone pre_tool advisories with the call's own tool result ([#75](https://github.com/noamsto/hookyard/issues/75)) ([8c802d5](https://github.com/noamsto/hookyard/commit/8c802d5faa839867d696aabe421f42b9e0600f2e))
* prettify doctor report ([#69](https://github.com/noamsto/hookyard/issues/69)) ([4c631e7](https://github.com/noamsto/hookyard/commit/4c631e71c6886f8a9fbe3af7ee1824f68ad50310))
* **priors:** gate 2 flags issues, PRs and URLs ingested through a shell ([#155](https://github.com/noamsto/hookyard/issues/155)) ([9e04995](https://github.com/noamsto/hookyard/commit/9e0499553eb369bec9deb6fd4c66a82d4298f854))
* **priors:** import sets aside linkers of held-back facts, flagged cycle members land ([#251](https://github.com/noamsto/hookyard/issues/251)) ([#265](https://github.com/noamsto/hookyard/issues/265)) ([aa70acf](https://github.com/noamsto/hookyard/commit/aa70acf84d516de37233c68c20e8a034f3e3af2a))
* **priors:** keep a work_names floor in the trust file ([#230](https://github.com/noamsto/hookyard/issues/230)) ([db7e0e0](https://github.com/noamsto/hookyard/commit/db7e0e01df4ad5b7d855c1fe2bdb7a850b353950))
* **priors:** pin each store's path and remote URL in the trust file, push only to the pin ([#245](https://github.com/noamsto/hookyard/issues/245)) ([49a5876](https://github.com/noamsto/hookyard/commit/49a5876f7563b77f6f3752416836f9ef17d3d15e))
* **priors:** pre_tool write guard for attest entries, reviewed claims and priors' dirs ([#263](https://github.com/noamsto/hookyard/issues/263)) ([37ea69e](https://github.com/noamsto/hookyard/commit/37ea69edc8db1b178cd878b467dcfd4f00afa9d2))
* **priors:** priors attest signs, commits and pushes attest entries ([#239](https://github.com/noamsto/hookyard/issues/239)) ([#286](https://github.com/noamsto/hookyard/issues/286)) ([dcc2d28](https://github.com/noamsto/hookyard/commit/dcc2d28bb1ceb7225d0505720ad5ea43832182b5))
* **priors:** priors import v0 for Claude Code memories (personal store) ([#262](https://github.com/noamsto/hookyard/issues/262)) ([431dd12](https://github.com/noamsto/hookyard/commit/431dd1261c00f355db40e6905ffffae6b7b5b6ca))
* **priors:** priors verify, the attestation verdict job ([#238](https://github.com/noamsto/hookyard/issues/238)) ([#281](https://github.com/noamsto/hookyard/issues/281)) ([b040426](https://github.com/noamsto/hookyard/commit/b0404261fce33bfe7d5e5e3f7a48294ebf3e693c))
* **priors:** read profile, org lists, store ids and trust_root from the root-owned trust file ([#227](https://github.com/noamsto/hookyard/issues/227)) ([32f89b4](https://github.com/noamsto/hookyard/commit/32f89b4f7e18e18ac5ba278317874dcb7612e26d))
* **priors:** remove attestation, make reviewed a plain label ([#290](https://github.com/noamsto/hookyard/issues/290)) ([44e83d8](https://github.com/noamsto/hookyard/commit/44e83d83e16cfc3e6a87264be8d5451ebee78a31))
* **priors:** send flagged facts to a per-fact review PR; re-tune provenance:shell for imports ([#301](https://github.com/noamsto/hookyard/issues/301)) ([8e17799](https://github.com/noamsto/hookyard/commit/8e17799b9f27fbfb49baff77b0521e6aadec537a))
* **priors:** session-start block drops facts already in MEMORY.md and groups by type ([#272](https://github.com/noamsto/hookyard/issues/272)) ([afbd1ca](https://github.com/noamsto/hookyard/commit/afbd1ca4ac9891db95b183737df79da0fa666a60))
* **priors:** v0 stores, gates, tier-1 index and search for the memory layer ([#141](https://github.com/noamsto/hookyard/issues/141)) ([0f3a73c](https://github.com/noamsto/hookyard/commit/0f3a73c8f0c3b9072747fd0fde0c3e49f3031b01))
* **priors:** verify reviewed-fact attestations at index time and in the commit gate ([#173](https://github.com/noamsto/hookyard/issues/173), slice A) ([#237](https://github.com/noamsto/hookyard/issues/237)) ([5b1e40d](https://github.com/noamsto/hookyard/commit/5b1e40da057560ef34017cf5bb189286c8533844))
* **priors:** write guard denies by default near stores ([#282](https://github.com/noamsto/hookyard/issues/282)) ([23e9846](https://github.com/noamsto/hookyard/commit/23e9846731936c94c48ef830dd960e6d7cfcf3b1))
* **priors:** write guard refuses only writes it can resolve into a store ([#288](https://github.com/noamsto/hookyard/issues/288)) ([#293](https://github.com/noamsto/hookyard/issues/293)) ([339be55](https://github.com/noamsto/hookyard/commit/339be55b7448ad0db6382ddd4c74f2ba2e197e43))
* **release:** publish prebuilt binaries on GitHub releases ([#313](https://github.com/noamsto/hookyard/issues/313)) ([2b75c2b](https://github.com/noamsto/hookyard/commit/2b75c2b6c202f0d8612cb482fe78476abeabbd3d))
* route pi agent_settled and codex/cursor session-end signals ([#82](https://github.com/noamsto/hookyard/issues/82)) ([d487953](https://github.com/noamsto/hookyard/commit/d48795336503897f0ad4045eb75fe61f2c066ae7))
* **schemas:** JSON Schemas for the hook envelope, hookyard.json manifest and record ([#307](https://github.com/noamsto/hookyard/issues/307)) ([a95a1c0](https://github.com/noamsto/hookyard/commit/a95a1c0f89afa2d88e6ea6643f78cf7be3f6cae0))
* **serve:** flow view as a decision Sankey; drop React Flow, ELK and React ([#104](https://github.com/noamsto/hookyard/issues/104)) ([f50e679](https://github.com/noamsto/hookyard/commit/f50e679250dc61168bb30d89ff09f28281ff7056))
* **serve:** flow view on React Flow + ELK; group clicks toggle what's drawn ([#99](https://github.com/noamsto/hookyard/issues/99)) ([6b778f1](https://github.com/noamsto/hookyard/commit/6b778f1e3e39d26bd64ad8d4a0be47336a2c3675))
* **serve:** live animated pipeline flow view ([#93](https://github.com/noamsto/hookyard/issues/93)) ([3fde258](https://github.com/noamsto/hookyard/commit/3fde2585f52eca6d48b31f340cd775e0e068804b))
* **serve:** pan, zoom and fit on the flow Sankey ([#107](https://github.com/noamsto/hookyard/issues/107)) ([d0b9718](https://github.com/noamsto/hookyard/commit/d0b97181b41810148fec7f3ceb809483dcefc16f))
* Stop turn_end decision slots for Claude Code and Codex ([#92](https://github.com/noamsto/hookyard/issues/92)) ([7f09923](https://github.com/noamsto/hookyard/commit/7f09923bd4539d4eec06ba64efef9272d2ad3b94))
* **verdict:** deliver Codex advice on all five advisory events ([#110](https://github.com/noamsto/hookyard/issues/110)) ([609c9e1](https://github.com/noamsto/hookyard/commit/609c9e185f3c5165fb3dc779b084b6ab153b3ba2))
* **verdict:** deliver Codex advice on SessionStart and UserPromptSubmit ([#101](https://github.com/noamsto/hookyard/issues/101)) ([454d40b](https://github.com/noamsto/hookyard/commit/454d40b0934bb0a6140433b1803056d983fb2540))
* **verdict:** deliver Cursor session_start and post_tool advice via additional_context ([#159](https://github.com/noamsto/hookyard/issues/159)) ([2a050e2](https://github.com/noamsto/hookyard/commit/2a050e2c0e2de8e1fe501554bde2fefc05f3ff59))


### Bug Fixes

* bound Codex block duplication with a structural strip anchor and doctor entry counts ([#66](https://github.com/noamsto/hookyard/issues/66)) ([730d0da](https://github.com/noamsto/hookyard/commit/730d0da6063e666919d8a09253791b496055014c))
* close hookyard serve review findings (PR [#68](https://github.com/noamsto/hookyard/issues/68) follow-up) ([#70](https://github.com/noamsto/hookyard/issues/70)) ([caa0788](https://github.com/noamsto/hookyard/commit/caa0788eaf2e8acfa0f5133179719f4cedb6f583))
* deliver advisory output on session_start and post_tool ([#36](https://github.com/noamsto/hookyard/issues/36)) ([0ef5ddb](https://github.com/noamsto/hookyard/commit/0ef5ddb0ef4b91340ad41c692f78357ff7e5f984)), closes [#27](https://github.com/noamsto/hookyard/issues/27)
* emit a stable stateDir router symlink instead of the profile path ([#62](https://github.com/noamsto/hookyard/issues/62)) ([dfbf33c](https://github.com/noamsto/hookyard/commit/dfbf33cc7eab74fb42650432dc8dfe2500196377))
* **hookyard:** make the build and dispatch e2e tests survive a loaded host ([#305](https://github.com/noamsto/hookyard/issues/305)) ([8733d20](https://github.com/noamsto/hookyard/commit/8733d204769de7e99fa62b7d1ed8041e4a5a14dc))
* preserve foreign fields in the Cursor hooks writer ([#34](https://github.com/noamsto/hookyard/issues/34)) ([a2511b4](https://github.com/noamsto/hookyard/commit/a2511b4894717f890be7b3726602299cdcc4601c)), closes [#31](https://github.com/noamsto/hookyard/issues/31)
* **priors:** accept top-level type and originSessionId in native memories ([#299](https://github.com/noamsto/hookyard/issues/299)) ([cb794c0](https://github.com/noamsto/hookyard/commit/cb794c00aa138682f3919e4d359353490fa9f689)), closes [#294](https://github.com/noamsto/hookyard/issues/294)
* **priors:** allow known data positions in the write guard ([#264](https://github.com/noamsto/hookyard/issues/264)) ([#267](https://github.com/noamsto/hookyard/issues/267)) ([44f4a4f](https://github.com/noamsto/hookyard/commit/44f4a4f579703ed26ce122c70cc01ecc98fdd981))
* **priors:** classify each remote by its raw and rewritten URLs ([#214](https://github.com/noamsto/hookyard/issues/214)) ([0744d35](https://github.com/noamsto/hookyard/commit/0744d351596e3faf67b6b78c0a9f8931b7701ddd))
* **priors:** close the bracketed-opener and mixed-rule gaps in the blunt pass ([#232](https://github.com/noamsto/hookyard/issues/232), [#233](https://github.com/noamsto/hookyard/issues/233)) ([#234](https://github.com/noamsto/hookyard/issues/234)) ([412693c](https://github.com/noamsto/hookyard/commit/412693c526b8fc13ae230c081628fed7b33d0e12))
* **priors:** close the three write-guard regressions from the default-deny redesign ([#285](https://github.com/noamsto/hookyard/issues/285)) ([f17c705](https://github.com/noamsto/hookyard/commit/f17c705c80d394c3380e607ad9a9b1c45f2c4a03))
* **priors:** close the write guard's open bypass classes ([#276](https://github.com/noamsto/hookyard/issues/276)) ([fc949ef](https://github.com/noamsto/hookyard/commit/fc949efb154dbe41548348f801c1e983343c5267))
* **priors:** coarse fail-closed pass for gate 2's literaliser misses ([#213](https://github.com/noamsto/hookyard/issues/213)) ([#252](https://github.com/noamsto/hookyard/issues/252)) ([770c71c](https://github.com/noamsto/hookyard/commit/770c71c24a5091a9005c98d52e5e667395486255))
* **priors:** derive the MEMORY.md fence delimiter from its body ([#131](https://github.com/noamsto/hookyard/issues/131)) ([#158](https://github.com/noamsto/hookyard/issues/158)) ([980b6f8](https://github.com/noamsto/hookyard/commit/980b6f8f7ac209b591f46f7d394ce88066569e86))
* **priors:** fold confusables before matching injected headers ([#132](https://github.com/noamsto/hookyard/issues/132)) ([#168](https://github.com/noamsto/hookyard/issues/168)) ([3d0dd0d](https://github.com/noamsto/hookyard/commit/3d0dd0d4279d92adc6ebe3c4a01b2f6f9d86e687))
* **priors:** gate 2 judges every listed name in a segment ([#176](https://github.com/noamsto/hookyard/issues/176)) ([38ef72a](https://github.com/noamsto/hookyard/commit/38ef72af330f84a57c047cd7c6dc39c0499b2b0d))
* **priors:** gate 2 parses commands as bash, closing the quote-glue class ([#212](https://github.com/noamsto/hookyard/issues/212)) ([f9f5e77](https://github.com/noamsto/hookyard/commit/f9f5e77e1e05a6606cdb272d2aef49aa5f7e22d6))
* **priors:** gate 2 sees quoted, fused and escaped gh words ([#166](https://github.com/noamsto/hookyard/issues/166)) ([ab1ea3d](https://github.com/noamsto/hookyard/commit/ab1ea3d117e0935b360d00a1902ebce444a01b46))
* **priors:** gate 2 shell matcher sees through any wrapper ([#161](https://github.com/noamsto/hookyard/issues/161)) ([30ab18a](https://github.com/noamsto/hookyard/commit/30ab18a55d843b4e93e38e692674647c003e53f0))
* **priors:** give the signer-hangs test a timeout that survives a loaded host ([#256](https://github.com/noamsto/hookyard/issues/256)) ([6639858](https://github.com/noamsto/hookyard/commit/663985861d709ababde8134941a56df48750fc97))
* **priors:** judge multi-value for loops per value in the write guard ([#270](https://github.com/noamsto/hookyard/issues/270)) ([#273](https://github.com/noamsto/hookyard/issues/273)) ([18a3edd](https://github.com/noamsto/hookyard/commit/18a3edd0cdee534c48213a1164279bd3a2049a38))
* **priors:** leave dirty non-fact paths out of store commits ([#153](https://github.com/noamsto/hookyard/issues/153)) ([c84b938](https://github.com/noamsto/hookyard/commit/c84b93842068c64e11fd81702936db5f11177025))
* **priors:** make the rules key additive over the built-in set ([#180](https://github.com/noamsto/hookyard/issues/180)) ([#202](https://github.com/noamsto/hookyard/issues/202)) ([88b57ca](https://github.com/noamsto/hookyard/commit/88b57cafcf561f2778f1ffd2e27cfb86fdc422c0))
* **priors:** match header imitations with a wildcard-token skeleton ([#169](https://github.com/noamsto/hookyard/issues/169)) ([#201](https://github.com/noamsto/hookyard/issues/201)) ([2c3e73e](https://github.com/noamsto/hookyard/commit/2c3e73ea7edc189c70224e830543cdbf05499d8a))
* **priors:** name the write guard's judged argument, document the sed residual ([#268](https://github.com/noamsto/hookyard/issues/268)) ([#275](https://github.com/noamsto/hookyard/issues/275)) ([bc1e436](https://github.com/noamsto/hookyard/commit/bc1e43603faddd3a516505d215354189b5c91d1a))
* **priors:** pin the scanner, git, ssh and rg at build time; drop the scanner key ([#216](https://github.com/noamsto/hookyard/issues/216)) ([1bac68d](https://github.com/noamsto/hookyard/commit/1bac68d4a8655682e08970537b396c5669c56534))
* **priors:** probe the blunt rule's shape boundaries and close five misses ([#219](https://github.com/noamsto/hookyard/issues/219)) ([#231](https://github.com/noamsto/hookyard/issues/231)) ([4297949](https://github.com/noamsto/hookyard/commit/429794925afb1755f22d3b6e0f2d1fae8c905b31))
* **priors:** push only the gated commit, without quoting remote output ([#146](https://github.com/noamsto/hookyard/issues/146)) ([4fc407d](https://github.com/noamsto/hookyard/commit/4fc407dbbb151aa406b83c9db559685dcca12266))
* **priors:** quote a list marker before a symbol-opened header ([#242](https://github.com/noamsto/hookyard/issues/242)) ([abc84b5](https://github.com/noamsto/hookyard/commit/abc84b5b95f1968d9cbdeb4c4b57cb524cec7ad2))
* **priors:** quote non-ASCII header- and bracket-shaped lines whole ([#199](https://github.com/noamsto/hookyard/issues/199), [#200](https://github.com/noamsto/hookyard/issues/200)) ([#218](https://github.com/noamsto/hookyard/issues/218)) ([2d3d9e4](https://github.com/noamsto/hookyard/commit/2d3d9e45e980a58a95472672b2736c50b63453f7))
* **priors:** re-check the state dir on every layer write ([#194](https://github.com/noamsto/hookyard/issues/194)) ([#195](https://github.com/noamsto/hookyard/issues/195)) ([3cd11c4](https://github.com/noamsto/hookyard/commit/3cd11c416f81e0cb667d7924eb62b4702edb502a))
* **priors:** read a table-shaped trust_root as attestation off ([#228](https://github.com/noamsto/hookyard/issues/228)) ([#243](https://github.com/noamsto/hookyard/issues/243)) ([90f3662](https://github.com/noamsto/hookyard/commit/90f3662d7176d842daa399d8044c3816e219238f))
* **priors:** refuse a state dir inside a git work tree ([#183](https://github.com/noamsto/hookyard/issues/183)) ([#193](https://github.com/noamsto/hookyard/issues/193)) ([04ed93e](https://github.com/noamsto/hookyard/commit/04ed93e97fdc1a0a836e3fbc426a54eed527ed2e))
* **priors:** refuse an unpinned store whose checkout reaches a remote outside git remote ([#279](https://github.com/noamsto/hookyard/issues/279)) ([9fe90b0](https://github.com/noamsto/hookyard/commit/9fe90b05f9914f2d905096855fda8354faef9f5d))
* **priors:** report a rules-file error from the session_start hook ([#217](https://github.com/noamsto/hookyard/issues/217)) ([#222](https://github.com/noamsto/hookyard/issues/222)) ([ce88ea6](https://github.com/noamsto/hookyard/commit/ce88ea657c64e687fcf588cd914be9777aedd4ba))
* **priors:** report config and trust-file failures from search on stderr ([#229](https://github.com/noamsto/hookyard/issues/229)) ([#244](https://github.com/noamsto/hookyard/issues/244)) ([fdc8a62](https://github.com/noamsto/hookyard/commit/fdc8a62e29a5ad4422e9fba06667d3eb16929d4a))
* **priors:** stop the write guard denying read-only sed scripts and jq filters ([#266](https://github.com/noamsto/hookyard/issues/266)) ([a27e139](https://github.com/noamsto/hookyard/commit/a27e1396478dd204183cbb745ef07cda7838140d))
* **priors:** treat the subagent prompt as a read in the write guard ([#291](https://github.com/noamsto/hookyard/issues/291)) ([#292](https://github.com/noamsto/hookyard/issues/292)) ([7ddfb56](https://github.com/noamsto/hookyard/commit/7ddfb564a8e2fda92ea0cf4a920b8033460906d3))
* **priors:** write guard allows git reflog reads and find starts set by a variable ([#297](https://github.com/noamsto/hookyard/issues/297)) ([9d878db](https://github.com/noamsto/hookyard/commit/9d878db47431b592ffb25ad17f2365ba102f7c9b))
* **serve:** count the live flow window across UTC midnight ([#149](https://github.com/noamsto/hookyard/issues/149)) ([b8091c6](https://github.com/noamsto/hookyard/commit/b8091c6f35d9f69f8c9ebac2b7b2fe0c2a63efe3))
* **serve:** end press on release outside body, let wheel scroll a fitted graph, fix band tooltip offset at zoom ([#109](https://github.com/noamsto/hookyard/issues/109)) ([7325ff2](https://github.com/noamsto/hookyard/commit/7325ff2d98feba9f78a98ef7b506408535f252e2))
* **serve:** ignore flow node clicks while a filter's reflow settles ([#113](https://github.com/noamsto/hookyard/issues/113)) ([#151](https://github.com/noamsto/hookyard/issues/151)) ([b3030ab](https://github.com/noamsto/hookyard/commit/b3030ab9d41322045474f69f910513a94dcef0f6))
* **serve:** keep pulse trail length constant across the leg bridge ([#148](https://github.com/noamsto/hookyard/issues/148)) ([aaed4d6](https://github.com/noamsto/hookyard/commit/aaed4d6e9fdbfe1bdbc1c855c5cd1ec9f8f9b3ea))
* **serve:** keep the flow outcome header inside the panel on an empty graph ([#150](https://github.com/noamsto/hookyard/issues/150)) ([6c494ba](https://github.com/noamsto/hookyard/commit/6c494ba2a0ba53b65f9e5ca586b7f1fb2949fb99))
* **serve:** never emit null for list fields on an empty state dir ([#98](https://github.com/noamsto/hookyard/issues/98)) ([9e90206](https://github.com/noamsto/hookyard/commit/9e90206bc8d50792fb3335970bad791837c4a99a))
* **serve:** sample pulse dots inside a frame in the pan/zoom e2e check ([#120](https://github.com/noamsto/hookyard/issues/120)) ([#165](https://github.com/noamsto/hookyard/issues/165)) ([14bce28](https://github.com/noamsto/hookyard/commit/14bce2862cc93e1e690a4e8e83b466d6ab60a101))
* skip the Codex and Cursor writes when there is nothing to do ([#35](https://github.com/noamsto/hookyard/issues/35)) ([f9e8b2f](https://github.com/noamsto/hookyard/commit/f9e8b2fd00b5e9f3d73e7340d4a45daddecad90d)), closes [#33](https://github.com/noamsto/hookyard/issues/33)
* skip the Pi settings write when there is nothing to do ([#32](https://github.com/noamsto/hookyard/issues/32)) ([ddb309d](https://github.com/noamsto/hookyard/commit/ddb309dbe73a3921b46a5b38e068e3d2d49e198b)), closes [#30](https://github.com/noamsto/hookyard/issues/30)
