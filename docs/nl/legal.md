# Licenties, handelsmerken en meldingen

sovereign-k8s valt onder **Apache-2.0**. Deze pagina legt uit wat dat dekt en hoe het project
werk van anderen buiten de code houdt.

## Geen verband met Red Hat

sovereign-k8s is een onafhankelijk project en **niet verbonden aan, goedgekeurd door of
gesponsord door Red Hat, Inc.** "Red Hat" en "OpenShift" zijn handelsmerken van Red Hat, Inc.
Ze staan in de documentatie alleen om te beschrijven waar de console op lijkt
("OpenShift-stijl"). De console heeft een eigen naam en een eigen logo.

## Wat origineel is

- De console is voor dit project in React geschreven. De vormgeving komt van
  [PatternFly](https://www.patternfly.org/) (MIT), een designsysteem dat iedereen mag gebruiken.
- De indeling (menu links, een overzicht met details, status en activiteit) volgt gangbare
  conventies voor clusterconsoles. Indelingen en ideeën zijn niet beschermd; code, logo's,
  iconen, screenshots en teksten wel, en die zijn dus niet gekopieerd.
- De screenshots in deze docs komen uit de console van dit project zelf.

## Regels voor bijdragers

1. Kopieer geen code, tekst, iconen of afbeeldingen van een ander product, ook geen "klein stukje".
   Schrijf het zelf, of gebruik een bibliotheek met een licentie die dat toestaat en zet die in `NOTICE`.
2. Voeg geen logo's, productnamen als merk of screenshots van andermans producten toe.
3. Gebruik geen echte bedrijfs-, klant- of thuisnetwerknamen in voorbeelden, screenshots of tests.
4. Nieuwe afhankelijkheden hebben een toegestane licentie nodig (MIT, ISC, BSD, Apache-2.0, 0BSD,
   CC0, Unlicense, BlueOak, PSF).

`tools/check_ip.py` controleert het mechanische deel in CI (elke push en pull request).

## Denk je dat hier iets van jou is?

Open een issue of schrijf de beheerder via het contact in `SECURITY.md`, met het bestand en waar
het van gekopieerd is. Het wordt gecontroleerd en, als het niet origineel is, snel verwijderd of
vervangen. Doe dit graag vóór een formele melding; het is de snelste weg.
