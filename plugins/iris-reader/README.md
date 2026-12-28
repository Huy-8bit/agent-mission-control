# iris-reader

Reads the definition of enquiries and calls GET routes of a Temenos IRIS API. It cannot send data and cannot clear a cache.

## Tools

- `get_enquiry_meta`: version and columns of an enquiry.
- `call_route`: one GET route, with the first rows of the answer.

## Settings

- **API base URL** (required): up to and including the version, such as `https://host.example/irf-provider-container/api/v1.0.0`. Plain `http` only for this machine.
- **Company id**: sent as the header `companyId`.
- **Allowed routes**: prefixes with commas, such as `party/customers,holdings`. When set, every other route is refused.
- **CA certificate (PEM)**: for a server with a certificate of a private authority.
- **Time limit (seconds)**: 5 to 300. Default 60.

## Secrets

None. An API that needs a sign-in is not supported.

## Permissions

A plugin is a program that runs with all rights of your user. The permissions below are what it does by itself; nothing enforces them.

- Network: only the address that you enter, only GET. A redirect to another host is refused
- Files: reads the CA certificate, when you choose one
- Other programs: none

## Limits

- Below `meta/` only the definition of an enquiry is open, and a route with `cache` in it is refused.
- Whether a GET route changes something is up to the API. Set **Allowed routes** if you are not sure.
- One answer holds at most 40,000 characters. A longer one says that it was cut. It shows 20 rows unless the agent asks for more, at most 500. An answer above 16 MB is refused.
- The rows are not changed: personal data in them reaches the agent and its provider.
