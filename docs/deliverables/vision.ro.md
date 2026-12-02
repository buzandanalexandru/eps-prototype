# EPS: platforma de ticketing a viitorului, deschisă oricărui organizator

## Ce înseamnă „next-gen” și de ce contează

Astăzi, un bilet NIBIRU e un PDF pe nume, pe care nu-l poți da altcuiva. Comisionul de 2,5% apare abia la plată, ziua vânzării e o cursă de refresh fără o coadă corectă, iar prietenii nu pot împărți o comandă. Pentru noi, „next-gen” înseamnă patru lucruri, toate funcționale deja în prototip:

- **Deschis, sub brandul fiecăruia.** Orice organizator își face cont, își construiește magazinul în editor și vinde sub propria marcă. NIBIRU e primul, dar nu e scris nicăieri în cod. Datele organizatorilor rămân separate.
- **Vânzare corectă, fără surprize.** Prețul final se vede de la primul ecran, fanii așteaptă într-o sală virtuală cu permise semnate, boții sunt depistați discret, iar dacă un procesator de plăți cade, plățile trec automat pe al doilea.
- **Fanul contează și după ce a cumpărat.** Prietenii cumpără împreună și fiecare își plătește partea; codul biletului se schimbă continuu, deci o captură de ecran nu ajută; biletul se revinde sau se transferă la prețul inițial, direct în EPS; există upgrade și un singur portofel.
- **AI-ul propune, omul decide.** Copilotul pregătește ciorne de evenimente și magazine, asistentul îi propune fanului un coș, iar asistenții AI caută în catalog prin MCP. Publicarea și cumpărarea rămân la un om.

## Primele 6 luni

- **Lunile 1–2:** plăți reale prin adaptorul existent (doi procesatori din România, ca trecerea automată să rămână reală), rambursări și chargeback-uri, facturare; un audit de securitate și GDPR.
- **Lunile 3–4:** aplicația de casă și de control acces ajunge la porți; bilete în Apple Wallet și Google Wallet; un partener de monedă electronică pentru portofel; următoarea vânzare NIBIRU se face prin EPS.
- **Lunile 5–6:** parteneri precum eMAG vând din aceeași capacitate; primii organizatori externi intră singuri pe platformă, cu acces la marketplace și MCP.

## 100.000 de oameni în 10 minute, cu boți și plăți care cad

Știm cine vine înainte de vânzare (conturi și preînregistrare). Cine ajunge devreme intră într-o precoadă, cu ordinea trasă la sorți, iar permisele semnate nu lasă pe nimeni să treacă în față. Ritmul de intrare se reglează după cât pot procesa plățile. Boții sunt punctați discret, iar doar cumpărătorii suspecți primesc un cod de verificare. Stoc împărțit în Redis, doi procesatori cu trecere automată, poduri mărite înainte de deschidere și o pagină statică de rezervă. Cifrele de pe `/scale`:

- **Măsurat** (k6, un singur pod): un pod de gateway a dus 300 de cereri pe secundă fără erori, un minim, nu un maxim. La 6 comenzi pe secundă, am oprit procesatorul A în timpul testului: toate cele 901 comenzi au fost plătite, 541 prin B, niciuna încasată de două ori.
- **Simulat** (în producție): 1.000 de clienți, 10% boți, procesatorul A căzut 45 de secunde; 97,3% dintre comenzile la care s-a apăsat „Plătește” au fost plătite; 22 din 100 de boți semnalați, niciun fan real.
- **Calculat:** nu am rulat 100.000 de clienți. Din cifrele unui pod, primele limite sunt Redis (pasul următor: Redis Cluster) și Postgres (un server principal de 8 CPU-uri nu ajunge, deci la un ritm sigur coada de 100.000 de fani se golește în circa 13 minute; pasul următor: o coadă de scriere). Testele au scos la iveală și un blocaj real, curățarea outbox-ului, pe care l-am rezolvat.

## Echipa

Șase oameni în primele 6 luni: un CTO pentru arhitectură și securitate; doi ingineri full-stack (Studio și editorul de magazine, respectiv aplicațiile pentru fani); un inginer backend pentru partea în Go și plăți; un designer UI pentru magazine, Studio și aplicațiile pentru fani; un inginer SRE/DevOps pentru cluster, teste de încărcare, monitorizare și lansări. Fiecare lucrează cu agenți AI și review-uri care încearcă să strice codul înainte de producție, cum a fost construit și acest prototip: 48 de ore, un om și o echipă de agenți.
