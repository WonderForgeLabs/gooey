# Gooey on Google Play

What Google Play is told about the app, and how a build gets there.

| File | What it is |
|---|---|
| `en-US/*.txt` | the listing's texts ([limits](https://support.google.com/googleplay/android-developer/answer/9859152)) |
| `icon.svg` | the icon: `rsvg-convert -w 512 -h 512 -o icon.png icon.svg` |
| `feature-graphic.svg` | the 1024 by 500 graphic: `rsvg-convert -o graphic.png feature-graphic.svg` |
| `privacy-policy.md` | the privacy policy. Its address on Play is this file's page on GitHub. |

`program/phone/listing_test.go` holds the texts to Play's lengths, and the
policy to the manifest's permissions.

## How a build gets there

`.github/workflows/android.yml` builds an app bundle for each push to main that
changes the app. Two jobs take it further, and each is off until its setup is
done:

1. **Sign** runs when the repository variable `ANDROID_RELEASE_CERT` is set.
   The key is a secret of the environment `android-release`, which only main
   may use, so no pull request reaches it. The run keeps the signed bundle as
   `bundle`.
2. **Upload to Google Play** runs when `PLAY_SERVICE_ACCOUNT` and
   `PLAY_WORKLOAD_PROVIDER` are set. It puts the bundle on the
   [internal testing track](https://support.google.com/googleplay/android-developer/answer/9845334)
   and on no other. A public release is made by a person, in the Play Console.

The version code is the run's number, and Play takes each one once. A re-run
keeps the number, so when Play has taken it, start a new run on main (Run
workflow) instead.

## Setting it up, once

1. The key: `.github/scripts/android-release-key.sh <1Password vault>`, on a machine of
   the owner's. On Play it is the
   [upload key](https://support.google.com/googleplay/android-developer/answer/9842756):
   Google signs what a phone installs with a key of its own.
2. In the Play Console, create the app and roll out the first signed bundle on
   the internal testing track by hand. **`io.wonderforge.gooey` is the app's id
   from then on, for good.** While the app is a draft there, the API can leave
   only draft releases.
3. In a Google Cloud project, let the workflow act as a service account, so
   that no Google key is stored:

   ```sh
   gcloud services enable androidpublisher.googleapis.com iamcredentials.googleapis.com sts.googleapis.com
   gcloud iam service-accounts create gooey-play
   gcloud iam workload-identity-pools create github --location=global
   gcloud iam workload-identity-pools providers create-oidc gooey --location=global \
     --workload-identity-pool=github --issuer-uri=https://token.actions.githubusercontent.com \
     --attribute-mapping='google.subject=assertion.sub,attribute.repository=assertion.repository' \
     --attribute-condition="assertion.repository == 'WonderForgeLabs/gooey' && assertion.ref == 'refs/heads/main' && assertion.environment == 'google-play'"
   gcloud iam service-accounts add-iam-policy-binding "gooey-play@$PROJECT_ID.iam.gserviceaccount.com" \
     --role=roles/iam.workloadIdentityUser \
     --member="principalSet://iam.googleapis.com/projects/$PROJECT_NUMBER/locations/global/workloadIdentityPools/github/attribute.repository/WonderForgeLabs/gooey"
   ```

4. In the Play Console, under Users and permissions, invite the service
   account's email for this app only, with the right to release to testing
   tracks.
5. In GitHub, make the environment `google-play` with `main` as its only
   branch, and set the two variables of the repository, not of the
   environment: `PLAY_SERVICE_ACCOUNT`, the service account's email, and
   `PLAY_WORKLOAD_PROVIDER`, the provider's full name.

## Answers for the Play Console

The developer signs Play's forms, so read each answer against the code first.

| Question | Answer | Why |
|---|---|---|
| Does the app collect or share data? | No | It sends its developer nothing. A server's page is the person's own choice of site, as in a browser, and Play leaves [such a web view](https://support.google.com/googleplay/android-developer/answer/10787469) out. |
| Ads | None | |
| Is all of the app open without a login? | Yes | A `.gooey` file needs no server. The reviewers can open `e2e/hello.gooey`. |
| Audience | 18 and over | It is a tool for people who write and run software. |

Before a public listing it also needs screenshots, made from demo pages, and,
for a new personal developer account, a closed test with 12 testers for 14 days
([Play's help](https://support.google.com/googleplay/android-developer/answer/14151465)).
