# Finding and fix routing

For each finding record location, reachable trigger, consequence, governing requirement when available, and a distinguishing check or suggested repair. **Must fix** covers a likely normal-use failure, data loss or a requirement violation. **Worth fixing** covers other material improvements. Complexity is independent of severity:

- **Trivial/easy**: a local repair at an existing seam, with clear expected behavior and low state or concurrency risk.
- **Medium**: a coordinated repair with known ownership. A fix that changes how concurrent writers preserve user data is at least medium, even when it takes one line.
- **Difficult**: new or uncertain ownership/lifecycle machinery, risky data migration, external protocol uncertainty or cross-system architecture.

Choose the unit's band by its hardest open fix. Write one **Fix model** recommendation using the [model routing table](MODEL-ROUTING.md) in the unit heading and repeat it in the human update. Reassess when its open findings change.
