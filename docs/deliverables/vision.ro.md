# EPS: următoarea platformă de ticketing, deschisă oricărui organizator

## Ce înseamnă „next-gen” aici și de ce

Azi, un bilet NIBIRU este un PDF nominal care nu poate fi dat mai departe, taxa de 2,5% apare abia la plată, ziua punerii în vânzare e o cursă de refresh fără o coadă corectă, grupurile nu își pot împărți o comandă, iar Beach, Please! rulează pe o a doua platformă. Next-gen înseamnă patru lucruri, toate funcționale în prototip:

- **Deschis și white-label.** Orice organizator își face cont, își construiește un magazin tematic în builder și vinde sub propria marcă; NIBIRU este organizatorul nr. 1, niciodată scris în cod. Datele organizatorilor sunt ținute separat.
- **Punere în vânzare corectă și onestă.** Prețuri finale din primul ecran, o sală de așteptare cu permise semnate, scor silențios pentru boți, doi procesatori de plăți cu comutare automată.
- **Fanul pe primul loc după cumpărare.** Cumpărare în grup (fiecare prieten își plătește partea), coduri care se schimbă și fac capturile de ecran inutile, revânzare și transfer la valoarea nominală în EPS, upgrade-uri, un singur portofel pentru toată călătoria.
- **AI care pregătește, nu acționează.** Un copilot pregătește ciorne de evenimente și magazine pentru organizator, un concierge propune coșuri fanului, iar asistenții AI ajung la catalog prin MCP; un om publică și cumpără întotdeauna.

## Primele 6 luni

- **Lunile 1–2:** plăți reale în spatele adaptorului existent (doi procesatori români, ca să rămână reală comutarea), rambursări și chargeback-uri, facturare; o revizuire de securitate și GDPR.
- **Lunile 3–4:** NIBIRU și Beach, Please! trec pe o singură platformă; aplicația de casă și de acces ajunge la porți; bilete în Apple și Google Wallet; un partener de monedă electronică pentru portofel.
- **Lunile 5–6:** canale partenere precum eMAG, ca magazine în plus pe aceeași capacitate; primii organizatori din afară prin înrolare self-service; marketplace-ul și accesul MCP deschise și pentru ei.

## 100.000 de oameni în 10 minute, cu boți și plăți care cad

Identitate înaintea cererii (conturi și preînregistrare), o precoadă care amestecă pe toți cei sosiți devreme, permise semnate ca nimeni să nu sară peste rând, un ritm de admitere stabilit după cât poate plăti checkout-ul, scor silențios pentru boți cu cod unic doar pentru cumpărătorii riscanți, stoc împărțit în Redis, doi procesatori cu comutare, poduri mărite înainte de deschidere și o pagină statică de rezervă. Cifrele de pe `/scale`:

- **Măsurat** (k6, un pod): un pod gateway a susținut 300 de cereri pe secundă fără erori, o limită inferioară. Într-un test de comutare la 6 comenzi pe secundă, procesatorul A a fost oprit în timpul rulării: toate cele 901 comenzi au fost plătite, 541 prin procesatorul B, niciuna încasată de două ori.
- **Simulat** (în producție): 1.000 de clienți, 10% boți, procesatorul A căzut 45 s; 97,3% dintre comenzile la care s-a apăsat Plătește au fost plătite; 22 din 100 de boți semnalați, 0 fani reali.
- **Calculat:** nu am rulat 100.000 de clienți. Din cifrele unui pod, primele limite sunt Redis (următorul pas: Redis Cluster) și Postgres (e nevoie de mai mult decât un primar de 8 CPU-uri, deci coada sigură golește 100.000 de fani în aproximativ 13 minute; următorul pas: o coadă de scriere). Testul de încărcare a găsit și a reparat și un blocaj real, curățarea outbox-ului.

## Echipa

Opt oameni în primele 6 luni: un CTO care răspunde și de arhitectură și securitate; trei ingineri full-stack (planul de control, builderul de magazine, aplicațiile pentru fani); doi ingineri backend pe planul de date în Go, plăți și fiabilitate; un designer de produs; un inginer QA și DevOps care răspunde de testele de încărcare și de lansări. Fiecare lucrează cu agenți AI și revizuire adversarială, așa cum a fost construit acest prototip: 48 de ore, un om, o echipă de agenți.
