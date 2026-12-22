# Changelog

## [0.3.0](https://github.com/fluencelabs/crossplane-provider-rauthy/compare/v0.2.0...v0.3.0) (2026-12-22)


### Features

* add the PasswordPolicy API ([46f8c1a](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/46f8c1abd37a9a19a02b35e91d38af51d79d0913))
* add the PasswordPolicy API ([b2c0c2f](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/b2c0c2fa712b1148fd7f7c95d8771ddfca5ad891))
* **passwordpolicy:** require leader election ([85f9ed5](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/85f9ed524b5569ce44bfcceb653235a71b8f407e))
* **passwordpolicy:** require leader election ([5dda111](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/5dda1112534648b6152ab2fe47aee2288a0beaed))
* reconcile PasswordPolicy write-only ([681c3f9](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/681c3f9aadabc50d280a1503a6024833b97bf967))
* reconcile PasswordPolicy write-only ([99bb01f](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/99bb01f57ae5734717162f8d9506d564edf95d8f))


### Bug Fixes

* admit only supported management policies on PasswordPolicy ([5186ae5](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/5186ae525940bcca0b651bd1a0e9479ec966a74d))
* **apis:** restore the exported ClientGroupKind as deprecated ([b8197a9](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/b8197a9318166729076e47e94e8a615cdede3be0))
* bump dependencies with known vulnerabilities ([0a7a916](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/0a7a916ca496a7f0e540ef9020e57552abf4b4cb))
* bump dependencies with known vulnerabilities ([f2a2282](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/f2a2282904fe04530ff33395e395c84d865cc69b))
* **client:** bound pending creation cleanup during deletion ([fdff472](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/fdff472e64a96f633282242d9767eec8cbfe4b98))
* **client:** do not finalize a delete while a creation may still land ([a0ddad1](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/a0ddad181f6fab7c3373e43d3a347ffd94541cb8))
* **client:** finish a pending delete only on a 404 seen after the wait ([b1f4d2c](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/b1f4d2c7f549e884300897290b2964400cc2b4da))
* **client:** settle a pending delete by when the GET started ([c29d6d6](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/c29d6d64d87745f236a7f7bd62a6e658f0dcbf48))
* derive a config's Rauthy instance the way Connect does ([3687a4c](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/3687a4c9619a0cbacfb454c8387ad30a6b69c82c))
* distinguish route 404s from missing Rauthy clients ([00eca30](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/00eca304efcad937c4ca36c56ab955beffca58fd))
* guard manual client cleanup and verify HTTP timeout ([e3e98ed](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/e3e98ed8794b2a51840ffec49717ae7339e5f20c))
* let the older PasswordPolicy keep its backend ([56d4d20](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/56d4d20c2306a408e2161707a508a7609ff280ad))
* make PasswordPolicy namespaced ([7931af0](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/7931af0441b9098397203751baf149febc3a0b80))
* name a timeout or cancellation in the PasswordPolicy guard's unknown refusal ([6c6733a](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/6c6733ad4b5ad8ff4948b4fd252e30d0a5fcc20e))
* **passwordpolicy:** distrust a write record across spec edits and unconfirmed writes ([3a283a8](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/3a283a8f4c08c853778105ba1fd123f7f103abeb))
* **passwordpolicy:** forget the applied hash when the guard refuses a write ([1314053](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/1314053ae7105aeab21be9b4814c45a0158774dd))
* **passwordpolicy:** keep Rauthy addresses out of write errors ([02a148d](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/02a148da0bc0393b9cd43a93255bf81aa6215385))
* **passwordpolicy:** keep the earlier record when Rauthy refuses a write ([2dcc4cf](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/2dcc4cf49ddbbb197863210edfd6de986c6ee34c))
* **passwordpolicy:** record a failed write as unconfirmed ([18a34ae](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/18a34ae75917b8f266532b779e9ba437a5100a2f))
* **passwordpolicy:** trust a write record only while it is confirmed and the last one ([5276250](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/52762508d2f48ee2800be6ace00014c638ec655c))
* **provider:** refuse a password-policy namespace that is not a namespace name ([35cc4c2](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/35cc4c260c13a8134365d8322608f7b544e03a31))
* **rauthyconn:** classify a TLS alert from the server as a TLS failure ([bdea30f](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/bdea30f58f1e2388e716752cc50996eb83e180bd))
* **rauthyconn:** keep an answer's message only under Rauthy's own error codes ([4686c15](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/4686c15882ec605b50c218dadd9642a254c01f90))
* **rauthyconn:** point to the message or the code of an answer without a Rauthy code ([ee08622](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/ee086229637684cd492eaa296ebbdda5028e6366))
* **rauthyconn:** point to the provider log only for a message it holds ([46c110a](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/46c110ac31a60314f6f76d7d5358288fced85bbc))
* **rauthyconn:** report a missing or blank API key as a credentials error ([86e5c4a](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/86e5c4ace1814874a5726cd966d808a88684e446))
* **rauthyconn:** show only Rauthy's own message from an answer ([6996954](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/69969549d5b559a3321222f310d2cd16d2ae6bc1))
* **rauthyconn:** show Rauthy's error code in status, never its message ([055dd7c](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/055dd7c7a29b3342acd150c35bf02098c098dbe1))
* refuse the management policies the PasswordPolicy CRD refuses ([a130249](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/a130249a41a51f2742fcd956b4b759677663cd0c))
* require a post-expiry 404 for pending client deletion ([30c6674](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/30c6674744f9cd731955985f039fb135490dac18))
* retain pending creation proof during deletion ([4ecbac1](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/4ecbac131a4505a058086be460c0b1620c4e850d))
* settle pending deletion using GET start time ([7ed270a](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/7ed270a416a464fd0cdff46fb0b35129871ff644))
* tell an unknown rival apart from a known one in the PasswordPolicy guard ([f3f9ab1](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/f3f9ab1935bf348798247aeea99010567db745e9))
* track PasswordPolicy usage beside the namespaced resource ([f5d4564](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/f5d456413cdf3012831cd0c6d0362c5d7cb89a62))
* write PasswordPolicies from one namespace and one writer at a time ([bd8c9aa](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/bd8c9aa3aa1583cc0331bf8ebf6c42ce9034ebf0))

## [0.2.0](https://github.com/fluencelabs/crossplane-provider-rauthy/compare/v0.1.1...v0.2.0) (2026-11-17)


### Features

* **client:** a public client must keep S256 among its PKCE methods ([4b3ae36](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/4b3ae366917ab6fdeb2ee927c5eb25983b4f0770))
* **client:** a public client must keep S256 among its PKCE methods ([f973004](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/f9730045c86231ff65fb770745e04557944667f6))


### Bug Fixes

* align client constraints and bind ownership to Rauthy ([1869174](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/1869174f66ec2db783869212b8d67af980effc78))
* align client constraints with Rauthy and bind ownership to the Rauthy instance ([02b3ad7](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/02b3ad70f238c2bd874cf8e7b30ebf42aa834858))
* **client:** bind ownership records from earlier releases to the current backend ([22887df](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/22887dfd5fe355c7f4bd23710ebe805ac50bddf8))
* **client:** clear Ready whenever Observe refuses or fails ([35afcb8](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/35afcb8d6f6301c04a57ad6d76b5c64924af5881))
* **client:** confirm ownership right before every write ([55ebeb4](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/55ebeb4ce401cb378f34b6df05debf6921e37722))
* **client:** confirm ownership right before every write ([7ed7838](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/7ed783803c0e7e92e0250509fb436365a3d20a5c))
* **client:** exclude credentials from ownership backend identity ([da7214c](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/da7214cac3318a81a07f3150ef948eedbaeee111))
* **client:** keep credentials out of the ownership backend identity ([2b565b0](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/2b565b03086b6cdfaee5872b3bea170e4252caec))
* **client:** keep the creation proof until a late POST is settled ([e8dff1d](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/e8dff1daf0179e9972fc6b36a801dca002dbdee0))
* **client:** name the renamed backend field in the stale CRD check ([4b49a68](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/4b49a68b8fb68b6c49abca6e054ff7f54c998bc1))
* **client:** no SDK replays after the ownership check; check ownership before rollback ([23d0f4b](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/23d0f4b994dec48d1156898b194e5dc9ec01c164))
* **client:** publish the issuer exactly as discovery reports it ([bc2ccac](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/bc2ccacc2cd17fc21b358ce562a6aa0aad17b869))
* **client:** publish the issuer exactly as discovery reports it ([461952b](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/461952b65838303cbbf3f786bcf4bf105aaeff5a))
* **client:** record a fingerprint of the Rauthy backend, not its URL ([d643144](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/d643144b98c95f34ec6aee217500f75ec5e4ca26))
* **client:** recover concurrent creation and normalize empty names ([297bd8c](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/297bd8c5924f05b722983fbed66817de3edc8161))
* **client:** recover pending creation after transient failures ([114ded4](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/114ded4768891349df1c9c43ae3ba7173c48e978))
* **client:** refuse a public client whose observed PKCE methods lack S256 ([89260a8](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/89260a8c6ac50f308548007e5184825b5fa7de9c))
* **client:** refuse comma redirect URIs in the controller; a CEL rule over the list breaks CRD install ([1471361](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/1471361ea630e6714041ff53b254e6e49a598694))
* **client:** refuse commas in redirect URIs, name a stale CRD, tighten normalization tests ([cacb4f6](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/cacb4f65d521b17e38cfe0d79e7370755e5f6a9e))
* **client:** reject comma redirects and identify stale CRDs ([7dde186](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/7dde1863865b235d1b8c5838ac87d558d37907f6))
* **client:** reject unsafe observed public PKCE methods ([fd2024e](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/fd2024eab159498ff625abfb070ef0a9f18adc38))
* **client:** report an unparseable backend URL from Connect instead of panicking ([c5815e5](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/c5815e5f12e666a2675fbd971f90ca476c368392))
* **client:** retain creation proof across late POST commits ([bd78499](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/bd78499a0e1f2bd1ce9ec7cbb3df9034bff79419))
* **client:** unbound legacy records block other owners; split scope CSV before comparing ([bb1b5f6](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/bb1b5f64527404da96769a5f7e644b66fd677eeb))
* confirm client ownership before each write ([3a0c81d](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/3a0c81d3e6a0f38dac4b0d265db38f0ca71abf9a))

## [0.1.1](https://github.com/fluencelabs/crossplane-provider-rauthy/compare/v0.1.0...v0.1.1) (2026-11-16)


### Bug Fixes

* **client:** scopes and default scopes cannot be empty ([699ee6d](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/699ee6d1a9b52869f177fbe6bfc15653822b61cd))
* **client:** scopes and default scopes cannot be empty ([b4c18b4](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/b4c18b4b59d527792cb55e650df98e5e6d850e26))

## 0.1.0 (2026-11-15)


### Features

* API types for Client and ClusterProviderConfig ([0095987](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/0095987844baf8e6713d03ea2432c823b059a11d))
* bind the ownership record to the client secret ([c3ab4b7](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/c3ab4b7a77c8d02ff027c5f89e19f946f65e7bcb))
* Client controller ([792cd62](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/792cd62d382dd5bb71510f372e2afebc0c96853b))
* **client:** build on rauthy-go v0.1.0 and keep unmanaged client fields on update ([6a0c8ee](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/6a0c8eefbf31a2d753294da63b21b0b233514f9c))
* **client:** build on rauthy-go v0.1.0 and keep unmanaged client fields on update ([8a7e77a](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/8a7e77a4d078e872b6561fbc0f7c4eb4ec23b86d))
* **client:** let operators find the Client holding a blocking record ([b3337e8](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/b3337e8e6641b3e7190e62a2c0a6b96675dc1c80))


### Bug Fixes

* **client:** clear optional fields set to an empty list or string ([b6db8e5](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/b6db8e5440b46b2894a9b3b97f666b43afddb1e7))
* **client:** detect a CRD that prunes status.ownership from what the server stored ([70c8653](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/70c8653d8c5b836af14daadbbf289bfb07bb826e))
* **client:** refuse an id another Client records, in any namespace ([995782d](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/995782df487e9be3b180b14ca8203d5d6278a5ec))
* **client:** take the whole status patch answer into the reconciled object ([e6bbbd4](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/e6bbbd4f23c64f2b7332db911888ced59ec50f9e))
* confirm client ownership against the API server before acting ([ba0ad02](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/ba0ad029122fa444408b195d5a2ba0783d7b70db))
* keep the ownership record and the Rauthy client in step ([11cd558](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/11cd558a091f752c6cf6308b431287c0e2966fa8))
* never clear or release a record that names another client id ([0a90627](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/0a9062729e55ce206623ba8f89ef305787956ee4))
* **provider:** keep Secrets out of the manager cache ([3804e88](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/3804e88312fac97a9d22f83802d468610f80fb8a))
* record client ownership in the status subresource ([cc6542b](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/cc6542bedacece123c3a49a866b847cfaa2e6a38))
* record client ownership in the status subresource ([0523835](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/0523835a4e5acb22b8397636bde7867a0c239cdc))
* refuse a client whose secret does not match the ownership record ([aa6392a](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/aa6392aed466beb4b67afd9c9a34d66ebece30b2))


### Performance Improvements

* **client:** look other ownership records up in the cache on observe ([0835461](https://github.com/fluencelabs/crossplane-provider-rauthy/commit/0835461e67820314fa7f08d51ead7cd4f7f3a242))
